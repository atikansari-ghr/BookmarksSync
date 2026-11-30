package security

import (
	"context"
	"encoding/csv"
	"fmt"
	"io"
	"strconv"
	"strings"
	"time"
)

// Export limits. An export larger than these is cut off and says so in its last row.
const (
	MaxAuditExportRows   = 50_000
	MaxTrafficExportRows = 100_000
)

// Audit events for the protected exports.
const (
	EventAuditExported   = "audit_exported"
	EventTrafficExported = "traffic_exported"
)

// csvCell neutralizes values a spreadsheet would run as a formula. Every exported
// value is a code, a number, an address or a timestamp, but the guard keeps that true
// if a future event or category name starts with one of these characters.
func csvCell(s string) string {
	if s != "" && strings.ContainsRune("=+-@\t\r", rune(s[0])) {
		return "'" + s
	}
	return s
}

func writeCSV(w *csv.Writer, cells ...string) error {
	for i, c := range cells {
		cells[i] = csvCell(c)
	}
	return w.Write(cells)
}

// ExportAudit writes the audit entries recorded at or after since, newest first, as
// CSV. It returns the number of entries written. Entries hold only codes, numeric
// account ids, the client address and its country: never names, secrets, request
// bodies or bookmark data.
func (s *Service) ExportAudit(ctx context.Context, out io.Writer, since time.Time) (int, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id,created_at,event,outcome,COALESCE(method,''),COALESCE(actor_id,0),COALESCE(target_type,''),COALESCE(target_id,0),COALESCE(client_ip,''),COALESCE(country,'')
		FROM security_audit WHERE created_at >= ? ORDER BY id DESC LIMIT ?`, since.UnixMilli(), MaxAuditExportRows+1)
	if err != nil {
		return 0, err
	}
	defer rows.Close()
	w := csv.NewWriter(out)
	if err := writeCSV(w, "id", "time_utc", "event", "outcome", "method", "actor_id", "target_type", "target_id", "client_ip", "country"); err != nil {
		return 0, err
	}
	n := 0
	for rows.Next() {
		var e AuditEntry
		var at int64
		if err := rows.Scan(&e.ID, &at, &e.Event, &e.Outcome, &e.Method, &e.ActorID, &e.TargetType, &e.TargetID, &e.ClientIP, &e.Country); err != nil {
			return n, err
		}
		if n == MaxAuditExportRows {
			if err := writeCSV(w, "", "", "export_truncated", "", "", "", "", "", "", ""); err != nil {
				return n, err
			}
			break
		}
		if err := writeCSV(w, strconv.FormatInt(e.ID, 10), time.UnixMilli(at).UTC().Format(time.RFC3339), e.Event, e.Outcome, e.Method,
			idOrEmpty(e.ActorID), e.TargetType, idOrEmpty(e.TargetID), e.ClientIP, e.Country); err != nil {
			return n, err
		}
		n++
	}
	if err := rows.Err(); err != nil {
		return n, err
	}
	w.Flush()
	return n, w.Error()
}

// ExportTraffic writes the hourly traffic aggregates in [from, to) as CSV: hour,
// route category, status class, country, access decision and request count. These
// are the bounded aggregates the server keeps; no paths, queries or identifiers exist
// to export.
func (s *Service) ExportTraffic(ctx context.Context, out io.Writer, from, to time.Time) (int, error) {
	if !to.After(from) || to.Sub(from) > 366*24*time.Hour {
		return 0, fmt.Errorf("%w: invalid range", ErrInvalid)
	}
	if err := s.FlushTraffic(ctx); err != nil {
		s.log.Warn("security: traffic flush before export failed", "error", err.Error())
	}
	rows, err := s.db.QueryContext(ctx, `SELECT hour,category,status_class,country,decision,requests FROM traffic_hourly
		WHERE hour >= ? AND hour < ? ORDER BY hour,category,status_class,country,decision LIMIT ?`,
		from.UTC().Truncate(time.Hour).UnixMilli(), to.UnixMilli(), MaxTrafficExportRows+1)
	if err != nil {
		return 0, err
	}
	defer rows.Close()
	w := csv.NewWriter(out)
	if err := writeCSV(w, "hour_utc", "category", "status_class", "country", "decision", "requests"); err != nil {
		return 0, err
	}
	n := 0
	for rows.Next() {
		var k trafficKey
		var c int64
		if err := rows.Scan(&k.hour, &k.category, &k.status, &k.country, &k.decision, &c); err != nil {
			return n, err
		}
		if n == MaxTrafficExportRows {
			if err := writeCSV(w, "export_truncated", "", "", "", "", ""); err != nil {
				return n, err
			}
			break
		}
		if err := writeCSV(w, time.UnixMilli(k.hour).UTC().Format(time.RFC3339), k.category, k.status, k.country, k.decision, strconv.FormatInt(c, 10)); err != nil {
			return n, err
		}
		n++
	}
	if err := rows.Err(); err != nil {
		return n, err
	}
	w.Flush()
	return n, w.Error()
}

func idOrEmpty(id int64) string {
	if id <= 0 {
		return ""
	}
	return strconv.FormatInt(id, 10)
}
