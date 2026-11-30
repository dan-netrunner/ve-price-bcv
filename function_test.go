package bcv

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/bcrypt"
)

func TestArchiveAuth(t *testing.T) {
	hash, err := bcrypt.GenerateFromPassword([]byte("super-secret"), bcrypt.MinCost)
	if err != nil {
		t.Fatalf("failed to hash password: %v", err)
	}
	t.Setenv("ARCHIVE_PASSWORD_HASH", string(hash))

	t.Run("missing token returns 401", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodPut, "/archive", strings.NewReader(`{"usd_price":"100"}`))
		rec := httptest.NewRecorder()
		GetBCVPrice(rec, req)
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("expected 401, got %d", rec.Code)
		}
	})

	t.Run("wrong token returns 401", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodPut, "/history", strings.NewReader(`{"usd_price":"100"}`))
		req.Header.Set("Authorization", "Bearer wrong-password")
		rec := httptest.NewRecorder()
		GetBCVPrice(rec, req)
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("expected 401, got %d", rec.Code)
		}
	})

	t.Run("valid Bearer token with invalid JSON returns 400", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodPut, "/archive", strings.NewReader(`{invalid`))
		req.Header.Set("Authorization", "Bearer super-secret")
		rec := httptest.NewRecorder()
		GetBCVPrice(rec, req)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("expected 400, got %d", rec.Code)
		}
	})

	t.Run("valid X-API-Key with missing prices returns 400", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodPut, "/history", strings.NewReader(`{"value_date":"Hoy"}`))
		req.Header.Set("X-API-Key", "super-secret")
		rec := httptest.NewRecorder()
		GetBCVPrice(rec, req)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("expected 400, got %d", rec.Code)
		}
	})

	t.Run("non-numeric price returns 400", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodPut, "/archive", strings.NewReader(`{"usd_price":"=SUM(A1:A2)"}`))
		req.Header.Set("Authorization", "Bearer super-secret")
		rec := httptest.NewRecorder()
		GetBCVPrice(rec, req)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("expected 400, got %d", rec.Code)
		}
	})

	t.Run("oversized body returns 413", func(t *testing.T) {
		bigPayload := `{"usd_price":"` + strings.Repeat("9", maxBodyBytes+10) + `"}`
		req := httptest.NewRequest(http.MethodPut, "/archive", strings.NewReader(bigPayload))
		req.Header.Set("Authorization", "Bearer super-secret")
		rec := httptest.NewRecorder()
		GetBCVPrice(rec, req)
		if rec.Code != http.StatusRequestEntityTooLarge {
			t.Fatalf("expected 413, got %d", rec.Code)
		}
	})
}

func TestRoutingAndSecurityHeaders(t *testing.T) {
	t.Run("unknown route returns 404 with security headers", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/unknown", nil)
		rec := httptest.NewRecorder()
		GetBCVPrice(rec, req)
		if rec.Code != http.StatusNotFound {
			t.Fatalf("expected 404, got %d", rec.Code)
		}
		if rec.Header().Get("X-Content-Type-Options") != "nosniff" {
			t.Fatal("missing X-Content-Type-Options header")
		}
		if rec.Header().Get("X-Frame-Options") != "DENY" {
			t.Fatal("missing X-Frame-Options header")
		}
	})

	t.Run("POST on root returns 405", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodPost, "/", nil)
		rec := httptest.NewRecorder()
		GetBCVPrice(rec, req)
		if rec.Code != http.StatusMethodNotAllowed {
			t.Fatalf("expected 405, got %d", rec.Code)
		}
	})

	t.Run("DELETE on /archive returns 405", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodDelete, "/archive", nil)
		rec := httptest.NewRecorder()
		GetBCVPrice(rec, req)
		if rec.Code != http.StatusMethodNotAllowed {
			t.Fatalf("expected 405, got %d", rec.Code)
		}
	})

	t.Run("OPTIONS returns 204", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodOptions, "/history", nil)
		rec := httptest.NewRecorder()
		GetBCVPrice(rec, req)
		if rec.Code != http.StatusNoContent {
			t.Fatalf("expected 204, got %d", rec.Code)
		}
	})
}

func TestDeduplication(t *testing.T) {
	entries := []HistoryEntry{
		{
			RecordedAt: "2026-11-30T13:20:00-04:00",
			ValueDate:  "Lunes, 30 Noviembre 2026",
			USD:        "928.54540000",
			EUR:        "1016.30222575",
		},
	}

	if _, found := findDuplicateEntry(entries, "Lunes, 30 Noviembre  2026"); !found {
		t.Fatal("expected duplicate match ignoring extra spaces")
	}

	if _, found := findDuplicateEntry(entries, "  lunes, 30 noviembre 2026 "); !found {
		t.Fatal("expected duplicate match ignoring case and surrounding spaces")
	}

	if _, found := findDuplicateEntry(entries, "Martes, 01 Diciembre 2026"); found {
		t.Fatal("did not expect duplicate match for different date")
	}
}

func TestNormalizePriceAndSanitize(t *testing.T) {
	tests := []struct {
		in   string
		want string
	}{
		{"928,54540000", "928.54540000"},
		{" 1.016,30222575 ", "1016.30222575"},
		{"1.234.567,89", "1234567.89"},
		{"1,016.30222575", "1016.30222575"},
		{"928.54540000", "928.54540000"},
		{"1.000.000", "1000000"},
		{"", ""},
	}

	for _, tc := range tests {
		got := normalizePrice(tc.in)
		if got != tc.want {
			t.Errorf("normalizePrice(%q) = %q; want %q", tc.in, got, tc.want)
		}
	}

	if got := sanitizeFormulaInput("=HYPERLINK(\"http://evil\")"); strings.HasPrefix(got, "=") {
		t.Errorf("expected formula prefix stripped, got %q", got)
	}
}

func TestMissingSpreadsheetConfig(t *testing.T) {
	t.Setenv("SPREADSHEET_ID", "")
	t.Setenv("SHEET_GID", "")
	if _, _, err := getSpreadsheetConfig(); err == nil {
		t.Fatal("expected error when SPREADSHEET_ID and SHEET_GID are unset")
	}
}

func TestNextBCVCacheExpiry(t *testing.T) {
	loc := vetLoc
	tests := []struct {
		name string
		now  time.Time
		want time.Time
	}{
		{
			name: "Monday before 09:00 expires same day 09:00",
			now:  time.Date(2026, 11, 30, 8, 15, 0, 0, loc),
			want: time.Date(2026, 11, 30, 9, 0, 0, 0, loc),
		},
		{
			name: "Monday at 09:00 expires same day 16:00",
			now:  time.Date(2026, 11, 30, 9, 0, 0, 0, loc),
			want: time.Date(2026, 11, 30, 16, 0, 0, 0, loc),
		},
		{
			name: "Monday at 16:00 expires Tuesday 09:00",
			now:  time.Date(2026, 11, 30, 16, 0, 0, 0, loc),
			want: time.Date(2026, 12, 1, 9, 0, 0, 0, loc),
		},
		{
			name: "Friday after 16:00 skips weekend to Monday 09:00",
			now:  time.Date(2026, 12, 4, 16, 30, 0, 0, loc),
			want: time.Date(2026, 12, 7, 9, 0, 0, 0, loc),
		},
		{
			name: "Saturday skips to Monday 09:00",
			now:  time.Date(2026, 12, 5, 12, 0, 0, 0, loc),
			want: time.Date(2026, 12, 7, 9, 0, 0, 0, loc),
		},
		{
			name: "Sunday skips to Monday 09:00",
			now:  time.Date(2026, 12, 6, 20, 0, 0, 0, loc),
			want: time.Date(2026, 12, 7, 9, 0, 0, 0, loc),
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := nextBCVCacheExpiry(tc.now)
			if !got.Equal(tc.want) {
				t.Fatalf("nextBCVCacheExpiry(%v) = %v; want %v", tc.now, got, tc.want)
			}
		})
	}
}
