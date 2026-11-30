package alerts_test

import (
	"context"
	"strings"
	"testing"

	"github.com/atikansari-ghr/BookmarksSync/internal/alerts"
	"github.com/atikansari-ghr/BookmarksSync/internal/security"
)

func (e *env) audit(event string, actor int64) {
	e.t.Helper()
	if err := e.sec.Record(context.Background(), security.Event{Event: event, Outcome: security.OutcomeSuccess, ActorID: actor, TargetType: "system"}); err != nil {
		e.t.Fatal(err)
	}
}

func TestAccessPolicyConfirmAndRollbackAlertAdmins(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	// Applying, cancelling and undo requests alone are not alerts: only a change that
	// took effect (confirmed) or rolled back is.
	e.audit("network_policy_applied", e.admin)
	e.audit("network_policy_canceled", e.admin)
	e.audit(alerts.EventPolicyConfirmed, e.admin)
	e.svc.Step(ctx)
	if items := e.inbox(e.admin); len(items) != 0 {
		t.Fatalf("acting admin alerted about own change: %+v", items)
	}
	items := e.inbox(e.admin2)
	if len(items) != 1 || items[0].Type != alerts.TypeAccessPolicyChanged || items[0].Params.Action != "confirmed" || !strings.Contains(items[0].Message, "now in effect") {
		t.Fatalf("other admin inbox = %+v", items)
	}
	if len(e.inbox(e.alice)) != 0 {
		t.Fatal("regular user received policy alert")
	}
	e.audit(alerts.EventPolicyRolledBack, 0)
	e.svc.Step(ctx)
	for _, uid := range []int64{e.admin, e.admin2} {
		items := e.inbox(uid)
		if len(items) == 0 || items[0].Params.Action != "rolled_back" || !strings.Contains(items[0].Message, "rolled back automatically") {
			t.Fatalf("admin %d inbox after rollback = %+v", uid, items)
		}
	}
}

func TestGeoIPUpdateFailureAlertsAdminsAndOps(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	if err := e.sec.Record(ctx, security.Event{Event: alerts.EventGeoIPFailed, Outcome: security.OutcomeFailure, TargetType: "system"}); err != nil {
		t.Fatal(err)
	}
	e.audit("geoip_update_succeeded", 0)
	e.svc.Step(ctx)
	items := e.inbox(e.admin)
	if len(items) != 1 || items[0].Type != alerts.TypeGeoIPUpdateFailed || !strings.Contains(items[0].Message, "scheduled GeoIP database update failed") || items[0].Severity != alerts.SeverityWarning {
		t.Fatalf("inbox = %+v", items)
	}
	if msgs := e.sender.all(); len(msgs) != 2 || msgs[0].dest != "ops" {
		t.Fatalf("ops messages = %+v", msgs)
	}
	// A repeat inside the cooldown folds into the same alert.
	if err := e.sec.Record(ctx, security.Event{Event: alerts.EventGeoIPFailed, Outcome: security.OutcomeFailure, ActorID: e.admin, TargetType: "system"}); err != nil {
		t.Fatal(err)
	}
	e.svc.Step(ctx)
	if items := e.inbox(e.admin2); len(items) != 1 || items[0].Occurrences != 2 {
		t.Fatalf("repeat not folded: %+v", items)
	}
}

func TestAccessRuleExpiryAlerts(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	at := e.clock.Now()
	for _, ev := range []alerts.Event{
		alerts.ExpiryEvent("allowance", "FR", "", at),
		alerts.ExpiryEvent("trusted", "", "198.51.100.0/24", at),
		alerts.ExpiryEvent("blocked", "", "2001:db8::/48", at),
	} {
		if err := e.svc.Emit(ctx, ev); err != nil {
			t.Fatalf("%+v: %v", ev, err)
		}
	}
	// Re-reporting the same expiry (a retried check) folds into the existing alert.
	if err := e.svc.Emit(ctx, alerts.ExpiryEvent("allowance", "FR", "", at)); err != nil {
		t.Fatal(err)
	}
	items := e.inbox(e.admin)
	if len(items) != 3 {
		t.Fatalf("inbox = %+v", items)
	}
	msgs := map[string]string{}
	for _, it := range items {
		if it.Type != alerts.TypeAccessRuleExpired {
			t.Fatalf("type = %s", it.Type)
		}
		msgs[it.Params.Action] = it.Message
	}
	if !strings.Contains(msgs["allowance"], "allowance for country FR ended") ||
		!strings.Contains(msgs["trusted"], "trusted network rule for 198.51.100.0/24") ||
		!strings.Contains(msgs["blocked"], "blocked network rule for 2001:db8::/48") {
		t.Fatalf("messages = %+v", msgs)
	}
	// Unmasked prefixes and unknown kinds are rejected.
	if err := e.svc.Emit(ctx, alerts.ExpiryEvent("trusted", "", "198.51.100.7/24", at)); err == nil {
		t.Fatal("unmasked prefix accepted")
	}
	if err := e.svc.Emit(ctx, alerts.ExpiryEvent("bogus", "", "198.51.100.0/24", at)); err == nil {
		t.Fatal("unknown kind accepted")
	}
}

func TestAnalyticsFailureAlertIsQueuedOnce(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	for i := 0; i < 3; i++ {
		if !e.svc.Queue(alerts.Event{Type: alerts.TypeAnalyticsFailure, DedupeKey: "traffic"}) {
			t.Fatal("queue refused")
		}
	}
	e.svc.Step(ctx)
	items := e.inbox(e.admin)
	if len(items) != 1 || items[0].Type != alerts.TypeAnalyticsFailure || items[0].Occurrences != 3 {
		t.Fatalf("inbox = %+v", items)
	}
}
