package cli

import (
	"bytes"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"

	"github.com/loosilo/contextswitch/internal/plugins"
	"github.com/loosilo/contextswitch/internal/ui"
)

// What a switch prints passes the writer that hides passwords. A cut that takes an address's // leaves
// its scheme and the … reading as a name and a password, which the writer then "hides".
func TestCutAddressIsNotReadAsOneWithAPassword(t *testing.T) {
	plain := []string{
		"postgres://app@db.bakery.internal.example.org:5432/orders_bakery",
		"postgres://app@db.butcher.internal.example.org:5432/orders_butcher",
		"postgres://reporting@db.butcher.internal.example.org:5432/orders",
		"https://deploy@registry.internal.example.org/team/shop/live/releases",
		"amqp://worker@queue-cluster.staging.internal.example.org:5672/jobs",
	}
	secret := []string{
		"postgres://app:zz-first@shop-database-cluster.live.internal.example.org:5432/shop",
		"postgres://app:zz-second@shop-database-cluster.staging.internal.example.org:5432/shop",
		"redis://cache:zz-third@cache.example.org:6379/0",
	}
	check := func(values []string, hasPassword bool) {
		t.Helper()
		for _, value := range values {
			for _, was := range values {
				if value == was {
					continue
				}
				for width := 40; width <= 80; width++ {
					var out bytes.Buffer
					a := &app{stderr: hiding{&out}, width: width}
					lane := ui.HereLane{Label: "DATABASE_URL", Value: plugins.HidePasswords("DATABASE_URL", value), Was: plugins.HidePasswords("DATABASE_URL", was)}
					a.printReportLanes([]ui.HereLane{lane}, width, false)
					got := out.String()
					for _, line := range strings.Split(strings.TrimSuffix(got, "\n"), "\n") {
						if n := ansi.StringWidth(line); n > width {
							t.Fatalf("width %d: line of %d cells for %s was %s:\n%s", width, n, value, was, got)
						}
					}
					if !hasPassword && strings.Contains(got, "••••••") {
						t.Fatalf("width %d: a password where there is none, for %s was %s:\n%s", width, value, was, got)
					}
					if strings.Contains(got, "zz-") {
						t.Fatalf("width %d: a password in:\n%s", width, got)
					}
				}
			}
		}
	}
	check(plain, false)
	check(secret, true)
}
