package sheet

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/amnasahamed/mhzwa/internal/extract"
	"google.golang.org/api/option"
	"google.golang.org/api/sheets/v4"
)

var seedHeaders = []string{
	"phone",
	"name",
	"whatsapp_name",
	"university",
	"referred_by",
	"source_type",
	"ad_set",
	"ad_title",
	"ad_id",
	"instagram_post_id",
	"instagram_url",
	"interest",
	"product",
	"country",
	"language",
	"notes",
	"last_message_at",
	"raw_last_message",
}

type Store struct {
	svc       *sheets.Service
	sheetID   string
	sheetName string
	mu        sync.Mutex
}

func New(ctx context.Context, credentialsFile, sheetID, sheetName string) (*Store, error) {
	svc, err := sheets.NewService(ctx, option.WithCredentialsFile(credentialsFile))
	if err != nil {
		return nil, fmt.Errorf("sheets service: %w", err)
	}
	s := &Store{svc: svc, sheetID: sheetID, sheetName: sheetName}
	if err := s.ensureSeedHeaders(ctx); err != nil {
		return nil, err
	}
	return s, nil
}

func (s *Store) ensureSeedHeaders(ctx context.Context) error {
	headers, err := s.readHeaders(ctx)
	if err != nil {
		return err
	}
	if len(headers) == 0 {
		return s.writeHeaders(ctx, seedHeaders)
	}
	// Ensure seed columns exist (append missing ones at end).
	existing := map[string]bool{}
	for _, h := range headers {
		existing[h] = true
	}
	var missing []string
	for _, h := range seedHeaders {
		if !existing[h] {
			missing = append(missing, h)
		}
	}
	if len(missing) == 0 {
		return nil
	}
	return s.writeHeaders(ctx, append(headers, missing...))
}

func (s *Store) Upsert(ctx context.Context, phone string, fields map[string]string, rawMessage string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	phone = digitsOnly(phone)
	if phone == "" {
		return fmt.Errorf("empty phone")
	}

	headers, rows, err := s.readAll(ctx)
	if err != nil {
		return err
	}

	// Normalize incoming field keys and ensure headers for new columns.
	normalized := map[string]string{}
	for k, v := range fields {
		nk := extract.NormalizeKey(k)
		v = strings.TrimSpace(v)
		if nk == "" || v == "" {
			continue
		}
		// Never let extract overwrite phone identity key via extra.
		if nk == "phone" {
			continue
		}
		normalized[nk] = v
	}
	normalized["last_message_at"] = time.Now().UTC().Format(time.RFC3339)
	normalized["raw_last_message"] = rawMessage

	headerSet := map[string]bool{}
	for _, h := range headers {
		headerSet[h] = true
	}
	changed := false
	for k := range normalized {
		if !headerSet[k] {
			headers = append(headers, k)
			headerSet[k] = true
			changed = true
		}
	}
	if changed {
		if err := s.writeHeaders(ctx, headers); err != nil {
			return err
		}
	}

	phoneCol := indexOf(headers, "phone")
	if phoneCol < 0 {
		return fmt.Errorf("phone column missing")
	}

	rowIdx := -1 // 0-based among data rows (excluding header)
	for i, row := range rows {
		if phoneCol < len(row) && digitsOnly(row[phoneCol]) == phone {
			rowIdx = i
			break
		}
	}

	out := make([]interface{}, len(headers))
	if rowIdx >= 0 {
		existing := rows[rowIdx]
		for i, h := range headers {
			var cur string
			if i < len(existing) {
				cur = existing[i]
			}
			if h == "phone" {
				out[i] = phone
				continue
			}
			if nv, ok := normalized[h]; ok && nv != "" {
				// Merge notes: append if both present and different.
				if h == "notes" && cur != "" && nv != cur && !strings.Contains(cur, nv) {
					out[i] = strings.TrimSpace(cur + " | " + nv)
				} else {
					out[i] = nv
				}
			} else {
				out[i] = cur
			}
		}
		a1 := fmt.Sprintf("%s!A%d", s.sheetName, rowIdx+2) // +1 header, +1 1-indexed
		_, err = s.svc.Spreadsheets.Values.Update(s.sheetID, a1, &sheets.ValueRange{
			Values: [][]interface{}{out},
		}).ValueInputOption("USER_ENTERED").Context(ctx).Do()
		return err
	}

	// New row
	for i, h := range headers {
		if h == "phone" {
			out[i] = phone
			continue
		}
		if nv, ok := normalized[h]; ok {
			out[i] = nv
		} else {
			out[i] = ""
		}
	}
	_, err = s.svc.Spreadsheets.Values.Append(s.sheetID, s.sheetName+"!A1", &sheets.ValueRange{
		Values: [][]interface{}{out},
	}).ValueInputOption("USER_ENTERED").InsertDataOption("INSERT_ROWS").Context(ctx).Do()
	return err
}

func (s *Store) readHeaders(ctx context.Context) ([]string, error) {
	resp, err := s.svc.Spreadsheets.Values.Get(s.sheetID, s.sheetName+"!1:1").Context(ctx).Do()
	if err != nil {
		return nil, fmt.Errorf("read headers: %w", err)
	}
	if len(resp.Values) == 0 || len(resp.Values[0]) == 0 {
		return nil, nil
	}
	headers := make([]string, 0, len(resp.Values[0]))
	for _, cell := range resp.Values[0] {
		headers = append(headers, extract.NormalizeKey(fmt.Sprint(cell)))
	}
	return headers, nil
}

func (s *Store) writeHeaders(ctx context.Context, headers []string) error {
	vals := make([]interface{}, len(headers))
	for i, h := range headers {
		vals[i] = h
	}
	_, err := s.svc.Spreadsheets.Values.Update(s.sheetID, s.sheetName+"!1:1", &sheets.ValueRange{
		Values: [][]interface{}{vals},
	}).ValueInputOption("RAW").Context(ctx).Do()
	if err != nil {
		return fmt.Errorf("write headers: %w", err)
	}
	return nil
}

func (s *Store) readAll(ctx context.Context) ([]string, [][]string, error) {
	resp, err := s.svc.Spreadsheets.Values.Get(s.sheetID, s.sheetName).Context(ctx).Do()
	if err != nil {
		return nil, nil, fmt.Errorf("read sheet: %w", err)
	}
	if len(resp.Values) == 0 {
		return nil, nil, nil
	}
	headers := make([]string, 0, len(resp.Values[0]))
	for _, cell := range resp.Values[0] {
		headers = append(headers, extract.NormalizeKey(fmt.Sprint(cell)))
	}
	var rows [][]string
	for _, raw := range resp.Values[1:] {
		row := make([]string, len(raw))
		for i, cell := range raw {
			row[i] = fmt.Sprint(cell)
		}
		rows = append(rows, row)
	}
	return headers, rows, nil
}

func indexOf(hs []string, key string) int {
	for i, h := range hs {
		if h == key {
			return i
		}
	}
	return -1
}

func digitsOnly(s string) string {
	var b strings.Builder
	for _, r := range s {
		if r >= '0' && r <= '9' {
			b.WriteRune(r)
		}
	}
	return b.String()
}
