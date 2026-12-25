// Package aws reads and writes the AWS CLI's own files: ~/.aws/config and the SSO token cache.
// coswitch calls the aws CLI for everything else, so it signs in exactly as the CLI does.
package aws

import (
	"bufio"
	"bytes"
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

type Profile struct {
	Name          string
	Session       string // sso_session
	StartURL      string // sso_start_url, on profiles without a session
	AccountID     string
	Role          string
	Region        string
	Account       string // account name, kept in a comment by discover
	Managed       bool   // inside coswitch's block
	SourceProfile string // source_profile for a role that uses another profile's credentials
	// CredentialsOnly is a profile the config file does not have: it is in the shared credentials file.
	CredentialsOnly bool
}

// ReadOnly is a role whose name says it only reads, such as ReadOnly or ReadOnlyAccess.
func (p *Profile) ReadOnly() bool { return strings.Contains(strings.ToLower(p.Role), "read") }

type Session struct{ Name, StartURL, Region string }

// Config is ~/.aws/config.
type Config struct {
	Path     string
	Profiles map[string]*Profile
	Order    []string
	Sessions map[string]*Session
	raw      []byte
}

const (
	blockBegin = "# BEGIN coswitch"
	blockEnd   = "# END coswitch"
)

// ConfigPath is where the AWS CLI reads its config.
func ConfigPath(home string) string {
	if p := os.Getenv("AWS_CONFIG_FILE"); p != "" {
		return p
	}
	return filepath.Join(home, ".aws", "config")
}

// CredentialsPath is where the AWS CLI reads access keys.
func CredentialsPath(home string) string {
	if p := os.Getenv("AWS_SHARED_CREDENTIALS_FILE"); p != "" {
		return p
	}
	return filepath.Join(home, ".aws", "credentials")
}

// Load reads the config, and the names of the profiles that only the shared credentials file has:
// the AWS CLI takes those too. A missing file is an empty one.
func Load(home string) (*Config, error) {
	path := ConfigPath(home)
	raw, err := os.ReadFile(path)
	if err != nil && !os.IsNotExist(err) {
		return nil, err
	}
	c, err := Parse(path, raw)
	if err != nil {
		return nil, err
	}
	// A credentials file that cannot be read adds no names; it must not stop the profiles of the config.
	if keys, err := os.ReadFile(CredentialsPath(home)); err == nil {
		c.addCredentials(keys)
	}
	return c, nil
}

// addCredentials adds the profiles named by a credentials file's sections, read as the AWS CLI
// reads them: the whole text between the brackets is the name, "profile x" included, and a line
// indented further than the key before it goes on with that key's value. Nothing under a section
// is kept: it is the keys.
func (c *Config) addCredentials(raw []byte) {
	sc := bufio.NewScanner(bytes.NewReader(raw))
	keyIndent := -1 // of the section's last key; -1 before its first
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || line[0] == '#' || line[0] == ';' {
			continue
		}
		indent := len(sc.Text()) - len(strings.TrimLeft(sc.Text(), " \t"))
		if keyIndent >= 0 && indent > keyIndent {
			continue
		}
		header, ok := strings.CutPrefix(line, "[")
		end := strings.LastIndex(header, "]")
		if !ok || end <= 0 {
			keyIndent = indent
			continue
		}
		keyIndent = -1
		if name := header[:end]; c.Profiles[name] == nil {
			c.Profiles[name] = &Profile{Name: name, CredentialsOnly: true}
			c.Order = append(c.Order, name)
		}
	}
}

// Parse reads an AWS config snapshot, such as a copy made before discover.
func Parse(path string, raw []byte) (*Config, error) {
	c := &Config{Path: path, Profiles: map[string]*Profile{}, Sessions: map[string]*Session{}, raw: raw}
	var prof *Profile
	var sess *Session
	managed := false
	sc := bufio.NewScanner(bytes.NewReader(raw))
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		switch {
		case line == blockBegin:
			managed = true
		case line == blockEnd:
			managed = false
		case strings.HasPrefix(line, "# account: ") && prof != nil:
			prof.Account = strings.TrimPrefix(line, "# account: ")
		case line == "" || line[0] == '#' || line[0] == ';':
		case line[0] == '[':
			name := strings.TrimSpace(strings.Trim(line, "[]"))
			prof, sess = nil, nil
			switch {
			case name == "default":
				prof = &Profile{Name: "default"}
			case strings.HasPrefix(name, "profile "):
				prof = &Profile{Name: strings.TrimSpace(strings.TrimPrefix(name, "profile "))}
			case strings.HasPrefix(name, "sso-session "):
				sess = &Session{Name: strings.TrimSpace(strings.TrimPrefix(name, "sso-session "))}
				c.Sessions[sess.Name] = sess
			}
			if prof != nil {
				prof.Managed = managed
				if _, seen := c.Profiles[prof.Name]; !seen {
					c.Order = append(c.Order, prof.Name)
				}
				c.Profiles[prof.Name] = prof
			}
		default:
			k, v, ok := strings.Cut(line, "=")
			if !ok {
				continue
			}
			k, v = strings.TrimSpace(k), strings.TrimSpace(v)
			if prof != nil {
				switch k {
				case "sso_session":
					prof.Session = v
				case "sso_start_url":
					prof.StartURL = v
				case "sso_account_id":
					prof.AccountID = v
				case "sso_role_name":
					prof.Role = v
				case "region":
					prof.Region = v
				case "source_profile":
					prof.SourceProfile = v
				}
			}
			if sess != nil {
				switch k {
				case "sso_start_url":
					sess.StartURL = v
				case "sso_region":
					sess.Region = v
				}
			}
		}
	}
	return c, sc.Err()
}

// Token is a cached SSO sign-in.
type Token struct {
	AccessToken  string `json:"accessToken"`
	ExpiresAt    string `json:"expiresAt"`
	RefreshToken string `json:"refreshToken"`
}

func (t *Token) Expiry() time.Time {
	if t == nil {
		return time.Time{}
	}
	for _, layout := range []string{time.RFC3339, "2006-01-02T15:04:05UTC"} {
		if e, err := time.Parse(layout, t.ExpiresAt); err == nil {
			return e
		}
	}
	return time.Time{}
}

func (t *Token) Valid() bool { return t != nil && t.AccessToken != "" && time.Now().Before(t.Expiry()) }

// TokenKey is what the CLI names a profile's token cache after: its session, or its start URL.
func (c *Config) TokenKey(p *Profile) string {
	if p.Session != "" {
		return p.Session
	}
	return p.StartURL
}

// ReadToken reads the cached token for a session name or start URL; nil when there is none.
func ReadToken(home, key string) *Token {
	sum := sha1.Sum([]byte(key))
	b, err := os.ReadFile(filepath.Join(home, ".aws", "sso", "cache", hex.EncodeToString(sum[:])+".json"))
	if err != nil {
		return nil
	}
	var t Token
	if json.Unmarshal(b, &t) != nil {
		return nil
	}
	return &t
}

// Raw is the file as it was read.
func (c *Config) Raw() []byte { return c.raw }

// UnmanagedProfileCount counts the config file's profiles outside coswitch's block: the person's own.
func (c *Config) UnmanagedProfileCount() int {
	n := 0
	for _, p := range c.Profiles {
		if !p.Managed && !p.CredentialsOnly {
			n++
		}
	}
	return n
}

// WithBlock is the file with coswitch's block of profiles replaced, everything outside it byte
// for byte. With no profile and no block yet, the file is as it was: no empty block.
func (c *Config) WithBlock(profiles []*Profile) ([]byte, error) {
	if len(profiles) == 0 && !bytes.Contains(c.raw, []byte(blockBegin)) {
		return c.raw, nil
	}
	var block strings.Builder
	block.WriteString(blockBegin + "\n# Written by `coswitch discover`, which replaces this block each time it runs.\n")
	for _, p := range profiles {
		fmt.Fprintf(&block, "\n[profile %s]\n", p.Name)
		if p.Account != "" {
			fmt.Fprintf(&block, "# account: %s\n", p.Account)
		}
		fmt.Fprintf(&block, "sso_session = %s\nsso_account_id = %s\nsso_role_name = %s\n", p.Session, p.AccountID, p.Role)
		if p.Region != "" {
			fmt.Fprintf(&block, "region = %s\n", p.Region)
		}
		if p.SourceProfile != "" {
			fmt.Fprintf(&block, "source_profile = %s\n", p.SourceProfile)
		}
	}
	block.WriteString(blockEnd + "\n")

	old := string(c.raw)
	var out string
	if i := strings.Index(old, blockBegin); i >= 0 {
		end := strings.Index(old[i:], blockEnd)
		if end < 0 {
			return nil, fmt.Errorf("%s has %q without %q; fix the file and run discover again", c.Path, blockBegin, blockEnd)
		}
		rest := strings.TrimPrefix(old[i+end+len(blockEnd):], "\n")
		out = old[:i] + block.String() + rest
	} else {
		if old != "" && !strings.HasSuffix(old, "\n\n") {
			old = strings.TrimRight(old, "\n") + "\n\n"
		}
		out = old + block.String()
	}
	return []byte(out), nil
}
