# Ve-Price-BCV

Servicio open source en Go que obtiene las tasas de cambio oficiales (USD y EUR) y la fecha valor desde el sitio web del Banco Central de Venezuela (BCV), exponiéndolas mediante una API HTTP JSON con caché en memoria y soporte opcional para almacenamiento histórico.

## Características

- **Consulta en vivo (`GET /`)**: extrae las tasas del BCV y las devuelve en JSON con caché en memoria configurable.
- **Histórico (`GET /history` o `GET /archive`)**: devuelve los registros históricos almacenados.
- **Archivado autenticado (`PUT /history` o `PUT /archive`)**: guarda un registro diario validado con `bcrypt`, evita duplicados por `value_date` y normaliza los montos numéricos (sin separador de miles y con punto decimal).
- **Seguridad**: cabeceras HTTP de seguridad (`X-Content-Type-Options`, `X-Frame-Options`, `Referrer-Policy`, `Content-Security-Policy`), validación de entrada, límite de tamaño de payload y sanitización contra inyección de fórmulas.

## Endpoints

| Método | Ruta | Autenticación | Descripción |
| :--- | :--- | :--- | :--- |
| `GET` | `/` | Pública | Devuelve las tasas actuales del BCV en JSON. |
| `GET` | `/history` o `/archive` | Pública | Devuelve el histórico de tasas almacenadas. |
| `PUT` | `/history` o `/archive` | Requerida | Archiva un registro diario (del body JSON o consultado automáticamente del BCV si el body está vacío). |

### Ejemplo de respuesta (`GET /`)

```json
{
  "usd_price": "928,54540000",
  "eur_price": "1.016,30222575",
  "value_date": "Lunes, 30 Noviembre 2026"
}
```

### Ejemplo de uso (`PUT /history`)

```bash
curl -X PUT http://localhost:8080/history \
  -H "Authorization: Bearer <TOKEN>" \
  -H "Content-Type: application/json"
```

## Configuración (Variables de entorno)

| Variable | Requerida para | Descripción |
| :--- | :--- | :--- |
| `PORT` | Ejecución local | Puerto del servidor HTTP (por defecto `8080`). |
| `CACHE_TTL_SECONDS` | Opcional | Sobreescribe en segundos el TTL del caché en memoria. Si no se define, el caché se reinicia automáticamente de lunes a viernes a las `09:00` y `16:00` (hora de Venezuela, `UTC-4`). |
| `ARCHIVE_PASSWORD_HASH` | `PUT /archive` y `/history` | Hash `bcrypt` del token/password autorizado para escribir en el histórico. |
| `SPREADSHEET_ID` | `/archive` y `/history` | Identificador de la hoja de cálculo para persistencia histórica. |
| `SHEET_GID` | `/archive` y `/history` | ID numérico (`gid`) de la pestaña destino. |

## Ejecución local

1. Clona el repositorio:

   ```bash
   git clone https://github.com/dan-netrunner/ve-price-bcv.git
   cd ve-price-bcv
   ```

2. Ejecuta el servidor HTTP:

   ```bash
   FUNCTION_TARGET=GetBCVPrice go run cmd/main.go
   ```

3. Prueba el endpoint:

   ```bash
   curl http://localhost:8080
   ```

## Pruebas

```bash
go test -v ./...
```

## Contribuciones

Las contribuciones son bienvenidas. Si deseas mejorar o ampliar la funcionalidad de este proyecto, abre un issue o envía un pull request.

## Licencia

Este proyecto está bajo la licencia MIT. Consulta [LICENSE](LICENSE) para más detalles.
