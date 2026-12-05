<div align="center">

# Ve-Price-BCV 💱

[![Live API](https://img.shields.io/badge/Live_API-api.netdan.dev%2Fbcv%2Fv1-00F0FF?style=for-the-badge&logo=go&logoColor=080B14)](https://api.netdan.dev/bcv/v1)
[![Go](https://img.shields.io/badge/Go-1.27-00ADD8?style=for-the-badge&logo=go&logoColor=white)](https://go.dev)
[![Cloud Functions](https://img.shields.io/badge/Cloud_Functions-Gen_2-4285F4?style=for-the-badge&logo=googlecloud&logoColor=white)](https://cloud.google.com/functions)
[![Colly](https://img.shields.io/badge/Colly-v2.1.0-FF6F00?style=for-the-badge)](https://go-colly.org)
[![License: MIT](https://img.shields.io/badge/License-MIT-7CC6BA?style=for-the-badge)](LICENSE)

**Servicio open source en Go que obtiene las tasas de cambio oficiales (`USD` y `EUR`) y la fecha valor desde el sitio web del Banco Central de Venezuela (BCV), exponiéndolas mediante una API HTTP JSON rápida con caché inteligente y archivo histórico.**

[🌐 Probar API en Vivo (`api.netdan.dev/bcv/v1`)](https://api.netdan.dev/bcv/v1) · [📊 Histórico Live (`/history`)](https://api.netdan.dev/bcv/v1/history) · [📦 Gateway (`ygdra`)](https://github.com/dan-netrunner/ygdra)

</div>

---

## ✨ Características

- **Consulta en vivo (`GET /`)**: extrae las tasas oficiales del BCV y las devuelve en JSON con caché en memoria inteligente (renovación automática lunes–viernes `09:00` y `16:00` UTC-4).
- **Histórico (`GET /history` o `GET /archive`)**: devuelve los registros históricos almacenados.
- **Archivado autenticado (`PUT /history` o `PUT /archive`)**: guarda un registro diario validado con `bcrypt`, evita duplicados por `value_date` y normaliza los montos numéricos.
- **Seguridad**: cabeceras HTTP de seguridad (`X-Content-Type-Options`, `X-Frame-Options`, `Referrer-Policy`, `Content-Security-Policy`), validación de entrada, límite de tamaño de payload y sanitización contra inyección de fórmulas.
- **Integración nativa con Daisy / Spendr**: alimenta el conversor `USD/EUR → VES` y el ticker BCV en vivo de [`daisy.netdan.dev`](https://daisy.netdan.dev).

---

## 📡 Endpoints

**Base URL en Producción (vía Ygdra Gateway):** [`https://api.netdan.dev/bcv/v1`](https://api.netdan.dev/bcv/v1)

| Método | Ruta | Autenticación | Descripción |
| :--- | :--- | :--- | :--- |
| `GET` | `/` | Pública | Devuelve las tasas actuales del BCV (`usd_price`, `eur_price`, `value_date`) en JSON. |
| `GET` | `/history` o `/archive` | Pública | Devuelve el histórico de tasas almacenadas. |
| `PUT` | `/history` o `/archive` | `Bearer` (`bcrypt`) | Archiva un registro diario (del body JSON o consultado automáticamente del BCV si el body está vacío). |

### Ejemplo de consulta en vivo (`GET /`)

```bash
curl -s https://api.netdan.dev/bcv/v1
```

```json
{
  "usd_price": "928,54540000",
  "eur_price": "1.016,30222575",
  "value_date": "Lunes, 30 Noviembre 2026"
}
```

### Ejemplo de archivado (`PUT /history`)

```bash
curl -X PUT https://<tu-servicio-interno>/history \
  -H "Authorization: Bearer <TOKEN>" \
  -H "Content-Type: application/json"
```

---

## ⚙️ Variables de Entorno

| Variable | Requerida para | Descripción |
| :--- | :--- | :--- |
| `PORT` | Ejecución local | Puerto del servidor HTTP (por defecto `8080`). |
| `CACHE_TTL_SECONDS` | Opcional | Sobreescribe en segundos el TTL del caché en memoria (por defecto se renueva L–V a las `09:00` y `16:00` UTC-4). |
| `ARCHIVE_PASSWORD_HASH` | `PUT /archive` y `/history` | Hash `bcrypt` del token autorizado para escribir en el histórico. |
| `SPREADSHEET_ID` | `/archive` y `/history` | Identificador de la hoja de cálculo para persistencia histórica. |
| `SHEET_GID` | `/archive` y `/history` | ID numérico (`gid`) de la pestaña destino. |

---

## 🚀 Ejecución Local y Pruebas

```bash
git clone https://github.com/dan-netrunner/ve-price-bcv.git
cd ve-price-bcv

# Ejecutar pruebas
go test -v ./...

# Levantar servidor local
FUNCTION_TARGET=GetBCVPrice go run cmd/main.go
```

## 📄 Licencia

Este proyecto está bajo la licencia **MIT**. Consulta [LICENSE](LICENSE) para más detalles.
