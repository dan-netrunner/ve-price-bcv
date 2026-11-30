package bcv

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"google.golang.org/api/option"
	"google.golang.org/api/sheets/v4"
)

// HistoryEntry representa un registro histórico almacenado en la hoja de cálculo.
type HistoryEntry struct {
	RecordedAt string `json:"recorded_at"`
	ValueDate  string `json:"value_date"`
	USD        string `json:"usd_price"`
	EUR        string `json:"eur_price"`
}

var (
	sheetsClientMu  sync.Mutex
	sheetsClient    *sheets.Service
	sheetTitleCache sync.Map // key: "spreadsheetID:gid" -> string

	historyCacheMu   sync.RWMutex
	historyCacheData []HistoryEntry
	historyCacheExp  time.Time
)

func getSpreadsheetConfig() (string, int64, error) {
	spreadsheetID := strings.TrimSpace(os.Getenv("SPREADSHEET_ID"))
	if spreadsheetID == "" {
		return "", 0, errors.New("SPREADSHEET_ID no configurado")
	}

	rawGID := strings.TrimSpace(os.Getenv("SHEET_GID"))
	if rawGID == "" {
		return "", 0, errors.New("SHEET_GID no configurado")
	}

	gid, err := strconv.ParseInt(rawGID, 10, 64)
	if err != nil {
		return "", 0, fmt.Errorf("SHEET_GID inválido: %w", err)
	}

	return spreadsheetID, gid, nil
}

func getSheetsService(ctx context.Context) (*sheets.Service, error) {
	sheetsClientMu.Lock()
	defer sheetsClientMu.Unlock()

	if sheetsClient != nil {
		return sheetsClient, nil
	}

	svc, err := sheets.NewService(ctx, option.WithScopes(sheets.SpreadsheetsScope))
	if err != nil {
		return nil, err
	}
	sheetsClient = svc
	return sheetsClient, nil
}

func resolveSheetTitle(ctx context.Context, svc *sheets.Service, spreadsheetID string, gid int64) (string, error) {
	cacheKey := fmt.Sprintf("%s:%d", spreadsheetID, gid)
	if cached, ok := sheetTitleCache.Load(cacheKey); ok {
		return cached.(string), nil
	}

	resp, err := svc.Spreadsheets.Get(spreadsheetID).
		Fields("sheets.properties(sheetId,title)").
		Context(ctx).
		Do()
	if err != nil {
		return "", fmt.Errorf("error consultando metadata del almacenamiento: %w", err)
	}

	for _, s := range resp.Sheets {
		if s.Properties != nil && s.Properties.SheetId == gid {
			sheetTitleCache.Store(cacheKey, s.Properties.Title)
			return s.Properties.Title, nil
		}
	}

	return "", fmt.Errorf("no se encontró la pestaña configurada (gid=%d)", gid)
}

func escapeSheetTitle(title string) string {
	return "'" + strings.ReplaceAll(title, "'", "''") + "'"
}

func cleanSpaces(s string) string {
	return strings.Join(strings.Fields(s), " ")
}

func normalizeValueDate(s string) string {
	return strings.ToLower(cleanSpaces(s))
}

// sanitizeFormulaInput previene inyección de fórmulas en hojas de cálculo.
func sanitizeFormulaInput(s string) string {
	s = cleanSpaces(s)
	s = strings.TrimLeft(s, "=+-@\t\r")
	return strings.TrimSpace(s)
}

// normalizePrice elimina separadores de miles y estandariza el separador decimal a punto.
func normalizePrice(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}

	lastDot := strings.LastIndex(s, ".")
	lastComma := strings.LastIndex(s, ",")

	switch {
	case lastDot != -1 && lastComma != -1:
		if lastComma > lastDot {
			s = strings.ReplaceAll(s, ".", "")
			s = strings.ReplaceAll(s, ",", ".")
		} else {
			s = strings.ReplaceAll(s, ",", "")
		}
	case lastComma != -1:
		if strings.Count(s, ",") == 1 {
			s = strings.ReplaceAll(s, ",", ".")
		} else {
			s = strings.ReplaceAll(s, ",", "")
		}
	case lastDot != -1:
		if strings.Count(s, ".") > 1 {
			s = strings.ReplaceAll(s, ".", "")
		}
	}

	return s
}

func toSheetNumber(s string) interface{} {
	if f, err := strconv.ParseFloat(s, 64); err == nil {
		return f
	}
	return sanitizeFormulaInput(s)
}

func parseRowsToEntries(rows [][]interface{}) []HistoryEntry {
	entries := make([]HistoryEntry, 0, len(rows))
	for i, row := range rows {
		if len(row) == 0 {
			continue
		}
		col := func(idx int) string {
			if idx >= len(row) || row[idx] == nil {
				return ""
			}
			return strings.TrimSpace(fmt.Sprint(row[idx]))
		}

		if i == 0 && strings.EqualFold(col(0), "recorded_at") {
			continue
		}

		entries = append(entries, HistoryEntry{
			RecordedAt: col(0),
			ValueDate:  col(1),
			USD:        col(2),
			EUR:        col(3),
		})
	}
	return entries
}

func findDuplicateEntry(entries []HistoryEntry, valueDate string) (HistoryEntry, bool) {
	target := normalizeValueDate(valueDate)
	if target == "" {
		return HistoryEntry{}, false
	}
	for _, entry := range entries {
		if normalizeValueDate(entry.ValueDate) == target {
			return entry, true
		}
	}
	return HistoryEntry{}, false
}

func invalidateHistoryCache() {
	historyCacheMu.Lock()
	historyCacheData = nil
	historyCacheExp = time.Time{}
	historyCacheMu.Unlock()
}

// AppendHistoryEntry guarda una fila con la tasa diaria, evitando duplicados por value_date.
// Retorna (entry, isDuplicate, err).
func AppendHistoryEntry(ctx context.Context, data BCVData) (HistoryEntry, bool, error) {
	spreadsheetID, gid, err := getSpreadsheetConfig()
	if err != nil {
		return HistoryEntry{}, false, err
	}

	svc, err := getSheetsService(ctx)
	if err != nil {
		return HistoryEntry{}, false, fmt.Errorf("error inicializando cliente de almacenamiento: %w", err)
	}

	title, err := resolveSheetTitle(ctx, svc, spreadsheetID, gid)
	if err != nil {
		return HistoryEntry{}, false, err
	}

	escapedTitle := escapeSheetTitle(title)

	existingResp, err := svc.Spreadsheets.Values.Get(spreadsheetID, escapedTitle+"!A:D").Context(ctx).Do()
	if err != nil {
		return HistoryEntry{}, false, fmt.Errorf("error leyendo registros existentes: %w", err)
	}

	safeValueDate := sanitizeFormulaInput(data.VDate)
	if len(existingResp.Values) == 0 {
		headerRange := &sheets.ValueRange{
			Values: [][]interface{}{
				{"recorded_at", "value_date", "usd_price", "eur_price"},
			},
		}
		_, err = svc.Spreadsheets.Values.Update(spreadsheetID, escapedTitle+"!A1:D1", headerRange).
			ValueInputOption("RAW").
			Context(ctx).
			Do()
		if err != nil {
			return HistoryEntry{}, false, fmt.Errorf("error escribiendo encabezados: %w", err)
		}
	} else {
		existingEntries := parseRowsToEntries(existingResp.Values)
		if dup, found := findDuplicateEntry(existingEntries, safeValueDate); found {
			return dup, true, nil
		}
	}

	vetLoc := time.FixedZone("VET", -4*3600)
	entry := HistoryEntry{
		RecordedAt: time.Now().In(vetLoc).Format(time.RFC3339),
		ValueDate:  safeValueDate,
		USD:        normalizePrice(data.USD),
		EUR:        normalizePrice(data.EUR),
	}

	row := &sheets.ValueRange{
		Values: [][]interface{}{
			{entry.RecordedAt, entry.ValueDate, toSheetNumber(entry.USD), toSheetNumber(entry.EUR)},
		},
	}

	_, err = svc.Spreadsheets.Values.Append(spreadsheetID, escapedTitle+"!A:D", row).
		ValueInputOption("RAW").
		InsertDataOption("INSERT_ROWS").
		Context(ctx).
		Do()
	if err != nil {
		return HistoryEntry{}, false, fmt.Errorf("error guardando registro: %w", err)
	}

	invalidateHistoryCache()
	return entry, false, nil
}

// GetHistoryEntries obtiene el histórico completo guardado, con caché en memoria.
func GetHistoryEntries(ctx context.Context) ([]HistoryEntry, error) {
	now := time.Now()
	historyCacheMu.RLock()
	if historyCacheData != nil && now.Before(historyCacheExp) {
		cached := make([]HistoryEntry, len(historyCacheData))
		copy(cached, historyCacheData)
		historyCacheMu.RUnlock()
		return cached, nil
	}
	historyCacheMu.RUnlock()

	spreadsheetID, gid, err := getSpreadsheetConfig()
	if err != nil {
		return nil, err
	}

	svc, err := getSheetsService(ctx)
	if err != nil {
		return nil, fmt.Errorf("error inicializando cliente de almacenamiento: %w", err)
	}

	title, err := resolveSheetTitle(ctx, svc, spreadsheetID, gid)
	if err != nil {
		return nil, err
	}

	escapedTitle := escapeSheetTitle(title)
	resp, err := svc.Spreadsheets.Values.Get(spreadsheetID, escapedTitle+"!A:D").Context(ctx).Do()
	if err != nil {
		return nil, fmt.Errorf("error leyendo registros históricos: %w", err)
	}

	entries := parseRowsToEntries(resp.Values)

	historyCacheMu.Lock()
	historyCacheData = make([]HistoryEntry, len(entries))
	copy(historyCacheData, entries)
	historyCacheExp = time.Now().Add(getCacheTTL())
	historyCacheMu.Unlock()

	return entries, nil
}
