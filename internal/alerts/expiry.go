package alerts

import (
	"strconv"
	"time"
)

// ExpiryEvent builds the access_rule_expired alert for a temporary country allowance
// ("allowance", with country) or an expiring IP/CIDR rule ("trusted" or "blocked",
// with cidr) that ended at at.
func ExpiryEvent(kind, country, cidr string, at time.Time) Event {
	p := Params{Action: kind}
	key := kind + ":"
	if kind == "allowance" {
		p.Country = country
		key += country
	} else {
		p.IP = cidr
		key += cidr
	}
	return Event{Type: TypeAccessRuleExpired, Params: p, DedupeKey: key + ":" + strconv.FormatInt(at.Unix(), 10)}
}
