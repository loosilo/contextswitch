package cli

import (
	"bytes"
	"strings"
	"testing"

	"github.com/loosilo/contextswitch/internal/aws"
	"github.com/loosilo/contextswitch/internal/config"
	"github.com/loosilo/contextswitch/internal/kube"
	"github.com/loosilo/contextswitch/internal/plugins"
	"github.com/loosilo/contextswitch/internal/terminal"
)

// web takes its profile from acme, so it uses acme-dev/Admin as much as acme does.
func inheritingApp(t *testing.T, stderr *bytes.Buffer) *app {
	cfg, err := config.Parse("contexts.yaml", []byte(`contexts:
  acme:
    aws:
      profile: acme-dev/Admin
  web:
    extends: acme
    kubernetes:
      context: acme-dev/web
`))
	if err != nil {
		t.Fatal(err)
	}
	return &app{cfg: cfg, reg: plugins.NewRegistry(nil), state: &terminal.State{}, stderr: stderr,
		lookup: func(string) (string, bool) { return "", false }}
}

func TestDiscoverWarnsAboutAnInheritedProfile(t *testing.T) {
	var out bytes.Buffer
	inheritingApp(t, &out).warnGone(found{Gone: []string{"acme-dev/Admin"}})
	if !strings.Contains(out.String(), "Context web uses aws.profile acme-dev/Admin, which is gone") {
		t.Errorf("no warning for web:\n%s", out.String())
	}
}

func TestDiscoverDoesNotOfferWhatAContextInherits(t *testing.T) {
	profiles := []*aws.Profile{{Name: "acme-dev/Admin", AccountID: "1", Account: "acme-dev", Role: "Admin"}}
	clusters := []kube.Cluster{{Context: "acme-dev/web", AccountID: "1", Name: "web"}}
	if got := inheritingApp(t, &bytes.Buffer{}).proposals(profiles, clusters); len(got) != 0 {
		t.Errorf("offered %+v, which web already switches to", got)
	}
}

func TestDiscoverQuotesContextInEditHint(t *testing.T) {
	var out bytes.Buffer
	a := inheritingApp(t, &out)
	a.cfg.Contexts["first user's"] = a.cfg.Contexts["web"]
	delete(a.cfg.Contexts, "web")
	a.cfg.Order[1] = "first user's"
	a.warnGone(found{Gone: []string{"acme-dev/Admin"}})
	if !strings.Contains(out.String(), "`coswitch edit "+terminal.Quote("first user's")+"`") {
		t.Fatalf("unquoted edit hint: %s", out.String())
	}
}
