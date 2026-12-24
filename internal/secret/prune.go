package secret

import (
	"bytes"
	"encoding/hex"
	"errors"
	"fmt"
	"os/exec"
	"sort"
	"strconv"
	"strings"
)

// Prune removes only this store's coswitch items that no remaining context names.
// Approval sees the exact items to delete. A partial result names successful deletions even
// when a later deletion fails.
func Prune(store Store, keep map[string]bool, approve func([]string) (bool, error)) ([]string, error) {
	// Bind enumeration and deletion to the same keychain, rather than the whole search list.
	if k, ok := store.(*keychain); ok {
		file, err := k.availableFile()
		if err != nil {
			return nil, err
		}
		store = &keychain{file: file}
	}
	items, err := store.Items()
	if err != nil {
		return nil, err
	}
	sort.Strings(items)
	var candidates []string
	for _, item := range items {
		if !keep[item] {
			candidates = append(candidates, item)
		}
	}
	if len(candidates) == 0 {
		return nil, nil
	}
	if approve == nil {
		return nil, errors.New("prune needs approval before deleting items")
	}
	approved, err := approve(append([]string(nil), candidates...))
	if err != nil || !approved {
		return nil, err
	}
	var removed []string
	for _, item := range candidates {
		if err := store.Delete(item); errors.Is(err, ErrNotFound) {
			continue
		} else if err != nil {
			return removed, fmt.Errorf("delete %s from %s: %w; retry with `coswitch secret prune`", item, store.Where(), err)
		}
		removed = append(removed, item)
	}
	return removed, nil
}

func (k *keychain) Items() ([]string, error) {
	out, err := runTool("security", nil, k.with("dump-keychain")...)
	if err != nil {
		return nil, err
	}
	var items []string
	for _, block := range strings.Split(string(out), "class: ") {
		if !strings.HasPrefix(block, `"genp"`+"\n") {
			continue
		}
		fields := map[string]string{}
		for _, line := range strings.Split(block, "\n") {
			for _, key := range []string{"acct", "svce"} {
				if value, ok := strings.CutPrefix(strings.TrimSpace(line), `"`+key+`"<blob>=`); ok {
					decoded, err := keychainAttribute(value)
					if err != nil {
						return nil, fmt.Errorf("read keychain metadata: %w; nothing was pruned", err)
					}
					fields[key] = decoded
				}
			}
		}
		if fields["svce"] == service {
			if fields["acct"] == "" {
				return nil, errors.New("coswitch keychain item has no account; nothing was pruned")
			}
			items = append(items, fields["acct"])
		}
	}
	return items, nil
}

func keychainAttribute(value string) (string, error) {
	if strings.HasPrefix(value, "0x") {
		encoded, _, _ := strings.Cut(value[2:], " ")
		b, err := hex.DecodeString(encoded)
		return string(b), err
	}
	if value == "<NULL>" {
		return "", nil
	}
	return strconv.Unquote(value)
}

func (secretTool) Items() ([]string, error) {
	// secret-tool prints values on stdout and attributes on stderr. Discard values.
	cmd, cancel := storeCommand("secret-tool", "search", "--all", "service", service)
	defer cancel()
	var metadata bytes.Buffer
	cmd.Stderr = &metadata
	err := cmd.Run()
	if err != nil {
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			if exit.ExitCode() == 1 && metadata.Len() == 0 {
				return nil, nil
			}
			return nil, toolError("secret-tool", diagnostic(metadata.Bytes(), err))
		}
		return nil, toolError("secret-tool", err.Error())
	}
	var items []string
	for _, line := range strings.Split(metadata.String(), "\n") {
		if line == "" {
			continue
		}
		if !strings.HasPrefix(line, "attribute.item = ") && line != "attribute.service = coswitch" {
			return nil, errors.New("could not read Secret Service item attributes; nothing was pruned")
		}
		if item, ok := strings.CutPrefix(line, "attribute.item = "); ok {
			if item == "" {
				return nil, errors.New("coswitch Secret Service item has no name; nothing was pruned")
			}
			items = append(items, item)
		}
	}
	if metadata.Len() > 0 && len(items) == 0 {
		return nil, errors.New("could not read Secret Service item names; nothing was pruned")
	}
	return items, nil
}
