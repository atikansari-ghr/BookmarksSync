// Package alerts keeps durable in-app alerts and queues email/Telegram copies of them
// (spec section 9).
//
// Sources: most alerts are derived from security_audit rows after they are committed,
// read in order through a persisted cursor, so an alert never exists for an action that
// was rolled back and a crash cannot lose one. Other features queue alerts directly
// with Queue after their change is committed (account security, sharing, backups,
// administrator account changes).
//
// Privacy: an alert stores only its type and a few validated parameters (an address,
// a country code, a count, an account id). Titles and messages are rendered from the
// fixed templates in this file, so user-supplied names, reasons, bookmark data and
// secrets cannot reach an alert, an email or a Telegram message.
package alerts

import (
	"encoding/json"
	"fmt"
	"net/netip"
	"strconv"
	"strings"
)

// Alert types. The set is fixed; administrators can turn each one off or change its
// default channels, and users can choose channels per type.
const (
	TypeFailedLoginBlock        = "failed_login_block"
	TypeIPBlockChanged          = "ip_block_changed"
	TypeSecuritySettingsChanged = "security_settings_changed"
	TypeNewLoginCountry         = "new_login_country"
	TypeNewLoginIP              = "new_login_ip"
	TypeTemporaryAccessLogin    = "temporary_access_login"
	TypeAccountSecurity         = "account_security"
	TypeSharing                 = "sharing"
	TypeAdminAccountChange      = "admin_account_change"
	TypeBackupFailure           = "backup_failure"
	TypeBackupSuccess           = "backup_success"
	TypeAccessPolicyChanged     = "access_policy_changed"
	TypeAccessRuleExpired       = "access_rule_expired"
	TypeGeoIPUpdateFailed       = "geoip_update_failed"
	TypeAnalyticsFailure        = "analytics_failure"
)

// Audiences.
const (
	AudienceUser   = "user"   // the account the event is about
	AudienceAdmins = "admins" // every active administrator
)

// Severities.
const (
	SeverityInfo     = "info"
	SeverityWarning  = "warning"
	SeverityCritical = "critical"
)

// Channels a user can pick per type.
const (
	ChannelInApp    = "in_app"
	ChannelEmail    = "email"
	ChannelTelegram = "telegram"
)

// Defaults are a type's built-in administrator defaults.
type Defaults struct {
	Enabled  bool `json:"enabled"`
	InApp    bool `json:"inApp"`
	Email    bool `json:"email"`
	Telegram bool `json:"telegram"`
	Ops      bool `json:"ops"`
}

// Def describes one alert type.
type Def struct {
	Type     string
	Audience string
	Severity string
	Defaults Defaults
	// OpsAllowed: the type may go to the operational recipients. Backup and admin
	// account alerts already reach them through the existing administrator alert
	// settings, so they are not sent twice.
	OpsAllowed bool
	// ExcludeActor: do not alert the administrator whose own action caused the event.
	ExcludeActor bool
	title        string
	message      func(Params) string
}

// Params are the only values an alert carries. Every field is validated before it is
// stored or rendered.
type Params struct {
	IP      string `json:"ip,omitempty"`      // IPv4/IPv6 address or a masked CIDR prefix
	Country string `json:"country,omitempty"` // ISO 3166-1 alpha-2
	Count   int    `json:"count,omitempty"`
	Action  string `json:"action,omitempty"` // fixed codes per type
	Trigger string `json:"trigger,omitempty"`
	Account int64  `json:"account,omitempty"` // affected account id (admin alerts)
}

var validActions = map[string]bool{
	"created": true, "lifted": true, // ip_block_changed
	"confirmed": true, "rolled_back": true, // access_policy_changed
	"allowance": true, "trusted": true, "blocked": true, // access_rule_expired
}
var validTriggers = map[string]bool{"manual": true, "scheduled": true}

// Validate rejects anything that is not one of the expected shapes.
func (p Params) Validate() error {
	if p.IP != "" {
		if _, err := netip.ParseAddr(p.IP); err != nil {
			pre, perr := netip.ParsePrefix(p.IP)
			if perr != nil || pre.Masked() != pre {
				return fmt.Errorf("alerts: invalid address parameter")
			}
		}
	}
	if p.Country != "" && !validCountry(p.Country) {
		return fmt.Errorf("alerts: invalid country parameter")
	}
	if p.Count < 0 || p.Count > 1_000_000 || p.Account < 0 {
		return fmt.Errorf("alerts: invalid numeric parameter")
	}
	if p.Action != "" && !validActions[p.Action] {
		return fmt.Errorf("alerts: invalid action parameter")
	}
	if p.Trigger != "" && !validTriggers[p.Trigger] {
		return fmt.Errorf("alerts: invalid trigger parameter")
	}
	return nil
}

func validCountry(c string) bool {
	if len(c) != 2 {
		return false
	}
	for _, r := range c {
		if r < 'A' || r > 'Z' {
			return false
		}
	}
	return true
}

func (p Params) encode() string {
	b, _ := json.Marshal(p)
	return string(b)
}

func decodeParams(s string) Params {
	var p Params
	if json.Unmarshal([]byte(s), &p) != nil || p.Validate() != nil {
		return Params{}
	}
	return p
}

func where(p Params) string {
	switch {
	case p.IP != "" && p.Country != "":
		return p.IP + " (" + p.Country + ")"
	case p.IP != "":
		return p.IP
	case p.Country != "":
		return "country " + p.Country
	}
	return "an unknown address"
}

func account(p Params) string {
	if p.Account > 0 {
		return "Account #" + strconv.FormatInt(p.Account, 10)
	}
	return "An account"
}

var catalog = []Def{
	{Type: TypeFailedLoginBlock, Audience: AudienceAdmins, Severity: SeverityWarning, OpsAllowed: true,
		Defaults: Defaults{Enabled: true, InApp: true, Ops: true},
		title:    "Address blocked after failed sign-ins",
		message: func(p Params) string {
			return fmt.Sprintf("Client address %s was blocked after %d failed sign-ins. Review Security & Access to lift the block if it is yours.", where(p), p.Count)
		}},
	{Type: TypeIPBlockChanged, Audience: AudienceAdmins, Severity: SeverityInfo, OpsAllowed: true, ExcludeActor: true,
		Defaults: Defaults{Enabled: true, InApp: true},
		title:    "Address block changed",
		message: func(p Params) string {
			if p.Action == "lifted" {
				return "An administrator lifted the block on " + where(p) + "."
			}
			return "An administrator blocked " + where(p) + "."
		}},
	{Type: TypeSecuritySettingsChanged, Audience: AudienceAdmins, Severity: SeverityInfo, OpsAllowed: true, ExcludeActor: true,
		Defaults: Defaults{Enabled: true, InApp: true},
		title:    "Security settings changed",
		message: func(Params) string {
			return "An administrator changed the sign-in protection or audit settings. Review Security & Access for details."
		}},
	{Type: TypeNewLoginCountry, Audience: AudienceUser, Severity: SeverityWarning,
		Defaults: Defaults{Enabled: true, InApp: true, Email: true, Telegram: true},
		title:    "Sign-in from a new country",
		message: func(p Params) string {
			return "Your account signed in from " + where(p) + " for the first time. If this was not you, change your password and review your sessions."
		}},
	{Type: TypeNewLoginIP, Audience: AudienceUser, Severity: SeverityInfo,
		Defaults: Defaults{Enabled: false, InApp: true},
		title:    "Sign-in from a new address",
		message: func(p Params) string {
			return "Your account signed in from " + where(p) + " for the first time. If this was not you, change your password and review your sessions."
		}},
	{Type: TypeTemporaryAccessLogin, Audience: AudienceAdmins, Severity: SeverityInfo, OpsAllowed: true,
		Defaults: Defaults{Enabled: true, InApp: true},
		title:    "Temporary password used",
		message: func(p Params) string {
			return account(p) + " signed in with a temporary password and must now choose a new one."
		}},
	{Type: TypeAccountSecurity, Audience: AudienceUser, Severity: SeverityInfo,
		Defaults: Defaults{Enabled: true, InApp: true},
		title:    "Account security changed",
		message: func(Params) string {
			return "A security setting on your account changed. If you did not make this change, review Account security now."
		}},
	{Type: TypeSharing, Audience: AudienceUser, Severity: SeverityInfo,
		Defaults: Defaults{Enabled: true, InApp: true},
		title:    "Sharing changed",
		message: func(Params) string {
			return "A sharing setting for your account changed. Review your sharing page for details."
		}},
	{Type: TypeAdminAccountChange, Audience: AudienceAdmins, Severity: SeverityInfo, ExcludeActor: true,
		Defaults: Defaults{Enabled: true, InApp: true},
		title:    "Account administration",
		message: func(Params) string {
			return "An administrator changed an account or sign-in setting. Review the admin activity page for details."
		}},
	{Type: TypeBackupFailure, Audience: AudienceAdmins, Severity: SeverityCritical,
		Defaults: Defaults{Enabled: true, InApp: true},
		title:    "Backup failed",
		message: func(p Params) string {
			return "A " + triggerName(p) + " backup run failed. Review Backups & Recovery for details."
		}},
	{Type: TypeBackupSuccess, Audience: AudienceAdmins, Severity: SeverityInfo,
		Defaults: Defaults{Enabled: true, InApp: false},
		title:    "Backup completed",
		message: func(p Params) string {
			return "A " + triggerName(p) + " backup run completed successfully."
		}},
	{Type: TypeAccessPolicyChanged, Audience: AudienceAdmins, Severity: SeverityWarning, OpsAllowed: true, ExcludeActor: true,
		Defaults: Defaults{Enabled: true, InApp: true},
		title:    "Access policy changed",
		message: func(p Params) string {
			if p.Action == "rolled_back" {
				return "An access policy change was not confirmed in time and was rolled back automatically. The previous policy is in effect again. Review Security & Access."
			}
			return "An administrator changed the geographic and network access policy, and the change is now in effect. Review Security & Access for details."
		}},
	{Type: TypeAccessRuleExpired, Audience: AudienceAdmins, Severity: SeverityInfo, OpsAllowed: true,
		Defaults: Defaults{Enabled: true, InApp: true},
		title:    "Temporary access rule ended",
		message: func(p Params) string {
			if p.Action == "allowance" {
				return "The temporary access allowance for " + where(p) + " ended. Clients there now follow the permanent country policy."
			}
			return "The " + ruleKind(p) + " for " + where(p) + " reached its expiry time and no longer applies."
		}},
	{Type: TypeGeoIPUpdateFailed, Audience: AudienceAdmins, Severity: SeverityWarning, OpsAllowed: true,
		Defaults: Defaults{Enabled: true, InApp: true, Ops: true},
		title:    "GeoIP database update failed",
		message: func(p Params) string {
			return "A " + triggerName(p) + " GeoIP database update failed. The previous database is still in use. Review the GeoIP database section of Security & Access."
		}},
	{Type: TypeAnalyticsFailure, Audience: AudienceAdmins, Severity: SeverityWarning, OpsAllowed: true,
		Defaults: Defaults{Enabled: true, InApp: true},
		title:    "Traffic analytics could not be saved",
		message: func(Params) string {
			return "Traffic analytics could not be written to the database, so recent counts may be missing. Sign-in protection still works. Check the server log and free disk space."
		}},
}

func ruleKind(p Params) string {
	if p.Action == "blocked" {
		return "blocked network rule"
	}
	return "trusted network rule"
}

func triggerName(p Params) string {
	if p.Trigger != "" {
		return p.Trigger
	}
	return "scheduled"
}

var byType = func() map[string]*Def {
	m := make(map[string]*Def, len(catalog))
	for i := range catalog {
		m[catalog[i].Type] = &catalog[i]
	}
	return m
}()

// Lookup returns the definition of an alert type.
func Lookup(alertType string) (Def, bool) {
	d, ok := byType[alertType]
	if !ok {
		return Def{}, false
	}
	return *d, true
}

// Types returns every alert type in display order.
func Types() []Def { return append([]Def(nil), catalog...) }

// Render returns the fixed title and message for a type and its parameters.
func Render(alertType string, p Params) (title, message string) {
	d, ok := byType[alertType]
	if !ok {
		return "BookmarksSync alert", "An alert was raised. Open BookmarksSync for details."
	}
	return d.title, d.message(p)
}

// renderExternal formats an email subject and a plain-text body. Telegram messages are
// sent without a parse mode, so no markup in the body is interpreted.
func renderExternal(alertType string, p Params, occurredAt string) (subject, body string) {
	title, msg := Render(alertType, p)
	subject = "BookmarksSync: " + title
	body = msg + "\nOccurred: " + occurredAt + "\n\nManage alerts under Account security > Notifications."
	return strings.ReplaceAll(subject, "\n", " "), body
}
