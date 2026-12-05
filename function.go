package bcv

import (
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/GoogleCloudPlatform/functions-framework-go/functions"
	"github.com/gocolly/colly/v2"
	"golang.org/x/crypto/bcrypt"
)

const (
	maxBodyBytes   = 16 << 10 // 16 KB
	maxFieldLength = 128
)

// BCVData representa las tasas de cambio obtenidas del BCV.
type BCVData struct {
	USD   string `json:"usd_price"`
	EUR   string `json:"eur_price"`
	VDate string `json:"value_date"`
}

var (
	sharedTransport = &http.Transport{
		DialContext: (&net.Dialer{
			Timeout:   10 * time.Second,
			KeepAlive: 30 * time.Second,
		}).DialContext,
		MaxIdleConns:        20,
		MaxIdleConnsPerHost: 10,
		IdleConnTimeout:     90 * time.Second,
		TLSClientConfig:     &tls.Config{InsecureSkipVerify: true}, // Certificado del BCV requiere omitir validación estricta
	}

	vetLoc = time.FixedZone("VET", -4*3600)

	liveCacheMu   sync.RWMutex
	liveCacheData BCVData
	liveCacheExp  time.Time

	errUnauthorized = errors.New("unauthorized")
)

func init() {
	functions.HTTP("GetBCVPrice", GetBCVPrice)
}

// nextBCVCacheExpiry calcula el próximo punto de reinicio del caché en hora de Venezuela (VET, UTC-4):
// lunes a viernes a las 09:00 y a las 16:00 (máximo 2 consultas al BCV por día hábil).
func nextBCVCacheExpiry(now time.Time) time.Time {
	t := now.In(vetLoc)
	isWeekday := func(wd time.Weekday) bool {
		return wd >= time.Monday && wd <= time.Friday
	}

	if isWeekday(t.Weekday()) {
		morning := time.Date(t.Year(), t.Month(), t.Day(), 9, 0, 0, 0, vetLoc)
		if t.Before(morning) {
			return morning
		}
		afternoon := time.Date(t.Year(), t.Month(), t.Day(), 16, 0, 0, 0, vetLoc)
		if t.Before(afternoon) {
			return afternoon
		}
	}

	next := time.Date(t.Year(), t.Month(), t.Day(), 9, 0, 0, 0, vetLoc).AddDate(0, 0, 1)
	for !isWeekday(next.Weekday()) {
		next = next.AddDate(0, 0, 1)
	}
	return next
}

// computeCacheExpiry usa CACHE_TTL_SECONDS si está definido explícitamente;
// en caso contrario aplica el calendario de actualización del BCV (L-V 09:00 y 16:00 VET).
func computeCacheExpiry(now time.Time) time.Time {
	if raw := strings.TrimSpace(os.Getenv("CACHE_TTL_SECONDS")); raw != "" {
		if secs, err := strconv.Atoi(raw); err == nil && secs >= 0 {
			return now.Add(time.Duration(secs) * time.Second)
		}
	}
	return nextBCVCacheExpiry(now)
}

func getCacheTTL() time.Duration {
	now := time.Now()
	d := time.Until(computeCacheExpiry(now))
	if d < 0 {
		return 0
	}
	return d
}

// FetchBCVData consulta el sitio web del BCV y extrae las tasas de USD, EUR y la fecha valor,
// utilizando caché en memoria y reutilización de conexiones HTTP.
func FetchBCVData() (BCVData, error) {
	now := time.Now()
	liveCacheMu.RLock()
	if liveCacheData.USD != "" && now.Before(liveCacheExp) {
		cached := liveCacheData
		liveCacheMu.RUnlock()
		return cached, nil
	}
	liveCacheMu.RUnlock()

	c := colly.NewCollector()
	c.WithTransport(sharedTransport)
	c.SetRequestTimeout(15 * time.Second)

	var priceUSD, priceEUR, fechaValor string

	c.OnHTML("#dolar", func(e *colly.HTMLElement) {
		priceUSD = e.DOM.Find("strong").Text()
	})

	c.OnHTML("#euro", func(e *colly.HTMLElement) {
		priceEUR = e.DOM.Find("strong").Text()
	})

	c.OnHTML(".dinpro", func(e *colly.HTMLElement) {
		fechaValor = e.DOM.Find("span").Text()
	})

	if err := c.Visit("https://bcv.org.ve"); err != nil {
		return BCVData{}, fmt.Errorf("error consultando bcv.org.ve: %w", err)
	}

	data := BCVData{
		USD:   strings.TrimSpace(priceUSD),
		EUR:   strings.TrimSpace(priceEUR),
		VDate: cleanSpaces(fechaValor),
	}

	if data.USD != "" {
		exp := computeCacheExpiry(time.Now())
		if exp.After(time.Now()) {
			liveCacheMu.Lock()
			liveCacheData = data
			liveCacheExp = exp
			liveCacheMu.Unlock()
		}
	}

	return data, nil
}

func allowedCORSOrigins() map[string]bool {
	raw := strings.TrimSpace(os.Getenv("CORS_ORIGINS"))
	if raw == "" {
		raw = strings.Join([]string{
			"https://daisy.netdan.dev",
			"https://api.netdan.dev",
			"https://soul-cloud-tech.web.app",
			"https://soul-cloud-tech.firebaseapp.com",
			"http://localhost:8080",
			"http://localhost:8500",
			"http://localhost:5173",
		}, ",")
	}
	out := make(map[string]bool)
	for _, token := range strings.Split(raw, ",") {
		o := strings.TrimSpace(token)
		if o != "" && o != "*" {
			out[o] = true
		}
	}
	return out
}

func setSecurityHeaders(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("X-Frame-Options", "DENY")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("Strict-Transport-Security", "max-age=31536000; includeSubDomains")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; frame-ancestors 'none'")
	w.Header().Set("Permissions-Policy", "camera=(), microphone=(), geolocation=(), payment=(), usb=()")
	w.Header().Add("Vary", "Origin")

	origin := strings.TrimSpace(r.Header.Get("Origin"))
	if origin != "" && allowedCORSOrigins()[origin] {
		w.Header().Set("Access-Control-Allow-Origin", origin)
		w.Header().Set("Access-Control-Allow-Methods", "GET, PUT, OPTIONS")
		w.Header().Set("Access-Control-Allow-Headers", "Content-Type, Authorization, X-Forwarded-Authorization, X-API-Key, X-Request-Id")
	}
}

func writeJSON(w http.ResponseWriter, status int, cacheControl string, payload interface{}) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	if cacheControl != "" {
		w.Header().Set("Cache-Control", cacheControl)
	}
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(payload); err != nil {
		log.Printf("Error serializando respuesta JSON: %v", err)
	}
}

func extractAuthToken(r *http.Request) string {
	for _, headerName := range []string{"X-Forwarded-Authorization", "Authorization"} {
		if auth := strings.TrimSpace(r.Header.Get(headerName)); auth != "" {
			if len(auth) >= 7 && strings.EqualFold(auth[:7], "Bearer ") {
				return strings.TrimSpace(auth[7:])
			}
			return auth
		}
	}
	return strings.TrimSpace(r.Header.Get("X-API-Key"))
}

func verifyArchivePassword(r *http.Request) error {
	expectedHash := strings.TrimSpace(os.Getenv("ARCHIVE_PASSWORD_HASH"))
	if expectedHash == "" {
		return errors.New("ARCHIVE_PASSWORD_HASH no configurado en el servidor")
	}

	provided := extractAuthToken(r)
	if provided == "" || len(provided) > 72 {
		return errUnauthorized
	}

	if err := bcrypt.CompareHashAndPassword([]byte(expectedHash), []byte(provided)); err != nil {
		return errUnauthorized
	}

	return nil
}

func validateBCVPayload(data BCVData) error {
	usd := strings.TrimSpace(data.USD)
	eur := strings.TrimSpace(data.EUR)
	vdate := strings.TrimSpace(data.VDate)

	if usd == "" && eur == "" {
		return errors.New("debe incluir al menos usd_price o eur_price")
	}
	if len(usd) > maxFieldLength || len(eur) > maxFieldLength || len(vdate) > maxFieldLength {
		return errors.New("uno o más campos exceden la longitud máxima permitida")
	}
	if usd != "" {
		if _, err := strconv.ParseFloat(normalizePrice(usd), 64); err != nil {
			return errors.New("usd_price debe ser un valor numérico válido")
		}
	}
	if eur != "" {
		if _, err := strconv.ParseFloat(normalizePrice(eur), 64); err != nil {
			return errors.New("eur_price debe ser un valor numérico válido")
		}
	}
	return nil
}

// GetBCVPrice es el handler HTTP principal del servicio.
// Rutas soportadas:
//   - GET  /                 -> consulta las tasas del BCV y retorna JSON
//   - GET  /archive|/history -> retorna el histórico guardado
//   - PUT  /archive|/history -> guarda el valor diario en el histórico (requiere autenticación)
func GetBCVPrice(w http.ResponseWriter, r *http.Request) {
	setSecurityHeaders(w, r)

	if r.Method == http.MethodOptions {
		w.WriteHeader(http.StatusNoContent)
		return
	}

	path := strings.TrimRight(r.URL.Path, "/")
	switch path {
	case "", "/":
		handleLivePrice(w, r)
	case "/health":
		writeJSON(w, http.StatusOK, "no-store", map[string]string{
			"status":  "ok",
			"service": "ve-price-bcv",
		})
	case "/archive", "/history":
		handleHistory(w, r)
	default:
		writeJSON(w, http.StatusNotFound, "no-store", map[string]string{
			"error": "ruta no encontrada; use /, /health, /archive o /history",
		})
	}
}

func handleLivePrice(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeJSON(w, http.StatusMethodNotAllowed, "no-store", map[string]string{
			"error": "método no permitido, use GET",
		})
		return
	}

	data, err := FetchBCVData()
	if err != nil {
		log.Printf("Error obteniendo datos del BCV: %v", err)
		writeJSON(w, http.StatusBadGateway, "no-store", map[string]string{
			"error": "no se pudieron obtener las tasas del BCV",
		})
		return
	}

	cacheHeader := fmt.Sprintf("public, max-age=%d", int(getCacheTTL().Seconds()))
	writeJSON(w, http.StatusOK, cacheHeader, data)
}

func handleHistory(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		entries, err := GetHistoryEntries(r.Context())
		if err != nil {
			log.Printf("Error leyendo histórico: %v", err)
			writeJSON(w, http.StatusBadGateway, "no-store", map[string]string{
				"error": "no se pudo obtener el histórico",
			})
			return
		}
		cacheHeader := fmt.Sprintf("public, max-age=%d", int(getCacheTTL().Seconds()))
		writeJSON(w, http.StatusOK, cacheHeader, map[string]interface{}{
			"count":   len(entries),
			"history": entries,
		})

	case http.MethodPut:
		if err := verifyArchivePassword(r); err != nil {
			if errors.Is(err, errUnauthorized) {
				writeJSON(w, http.StatusUnauthorized, "no-store", map[string]string{
					"error": "no autorizado",
				})
				return
			}
			log.Printf("Error de configuración de autenticación: %v", err)
			writeJSON(w, http.StatusInternalServerError, "no-store", map[string]string{
				"error": "servicio de autenticación no disponible",
			})
			return
		}

		body, err := io.ReadAll(io.LimitReader(r.Body, maxBodyBytes+1))
		if err != nil {
			writeJSON(w, http.StatusBadRequest, "no-store", map[string]string{
				"error": "no se pudo leer el cuerpo de la petición",
			})
			return
		}
		if len(body) > maxBodyBytes {
			writeJSON(w, http.StatusRequestEntityTooLarge, "no-store", map[string]string{
				"error": "el cuerpo de la petición excede el tamaño máximo permitido",
			})
			return
		}

		var data BCVData
		trimmedBody := strings.TrimSpace(string(body))
		if trimmedBody == "" || trimmedBody == "{}" {
			data, err = FetchBCVData()
			if err != nil {
				log.Printf("Error obteniendo datos del BCV para archivar: %v", err)
				writeJSON(w, http.StatusBadGateway, "no-store", map[string]string{
					"error": "no se pudieron obtener las tasas del BCV",
				})
				return
			}
		} else {
			if err := json.Unmarshal(body, &data); err != nil {
				writeJSON(w, http.StatusBadRequest, "no-store", map[string]string{
					"error": "JSON inválido; formato esperado: {\"usd_price\":\"...\",\"eur_price\":\"...\",\"value_date\":\"...\"}",
				})
				return
			}
			if err := validateBCVPayload(data); err != nil {
				writeJSON(w, http.StatusBadRequest, "no-store", map[string]string{
					"error": err.Error(),
				})
				return
			}
		}

		entry, isDuplicate, err := AppendHistoryEntry(r.Context(), data)
		if err != nil {
			log.Printf("Error guardando histórico: %v", err)
			writeJSON(w, http.StatusBadGateway, "no-store", map[string]string{
				"error": "no se pudo guardar el registro histórico",
			})
			return
		}

		if isDuplicate {
			writeJSON(w, http.StatusOK, "no-store", map[string]interface{}{
				"message":   "ya existe un registro para esta fecha valor, no se creó duplicado",
				"duplicate": true,
				"entry":     entry,
			})
			return
		}

		writeJSON(w, http.StatusCreated, "no-store", map[string]interface{}{
			"message":   "registro guardado exitosamente",
			"duplicate": false,
			"entry":     entry,
		})

	default:
		writeJSON(w, http.StatusMethodNotAllowed, "no-store", map[string]string{
			"error": "método no permitido, use GET o PUT",
		})
	}
}
