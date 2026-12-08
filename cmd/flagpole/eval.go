package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"text/tabwriter"

	"github.com/betulaydurmuss/flagpole/internal/flag"
	"github.com/betulaydurmuss/flagpole/internal/store"
)

func init() {
	register(command{"eval", "say what a user gets from flags, and why", evalCmd})
	register(command{"cleanup", "list flags that can come out of the code", cleanupCmd})
	register(command{"keys", "print the SDK key of each environment", keysCmd})
}

// attrs collects -attr name=value; values that look like numbers or
// booleans are passed as such, and a value with commas as a list.
type attrs map[string]any

func (a attrs) String() string { return "" }

func (a attrs) Set(s string) error {
	k, v, ok := strings.Cut(s, "=")
	if !ok || k == "" {
		return fmt.Errorf("%q: want name=value", s)
	}
	switch {
	case strings.Contains(v, ","):
		var list []any
		for _, p := range strings.Split(v, ",") {
			list = append(list, p)
		}
		a[k] = list
	case v == "true" || v == "false":
		a[k] = v == "true"
	default:
		if f, err := strconv.ParseFloat(v, 64); err == nil {
			a[k] = f
		} else {
			a[k] = v
		}
	}
	return nil
}

// openExisting opens a data directory that must already hold flags.
func openExisting(dir string) (*store.Store, error) {
	if _, err := os.Stat(filepath.Join(dir, "flags.json")); err != nil {
		return nil, fmt.Errorf("%s: no flags.json; start `flagpole serve -data %s` first", dir, dir)
	}
	return store.Open(dir, nil)
}

func evalCmd(args []string, stdout, stderr io.Writer) error {
	fs := newFlags("eval", stderr, "[flag...]")
	data := fs.String("data", "flagpole-data", "data directory")
	env := fs.String("env", "prod", "environment")
	key := fs.String("user", "", "the user's key")
	format := fs.String("format", "text", "text or json")
	a := attrs{}
	fs.Var(a, "attr", "a user attribute, name=value (repeatable; commas make a list)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *key == "" {
		return errors.New("-user is needed: flags are decided per user")
	}
	st, err := openExisting(*data)
	if err != nil {
		return err
	}
	snap, err := st.Snapshot(*env)
	if err != nil {
		return fmt.Errorf("environment %q: %w", *env, err)
	}
	keys := fs.Args()
	if len(keys) == 0 {
		for k, f := range snap.Flags {
			if !f.Archived {
				keys = append(keys, k)
			}
		}
	}
	sort.Strings(keys)
	u := flag.User{Key: *key, Attrs: a}
	results := []flag.Result{}
	for _, k := range keys {
		f := snap.Flags[k]
		if f == nil {
			return fmt.Errorf("no flag %q", k)
		}
		results = append(results, flag.Evaluate(f, *env, u, snap.Segments))
	}
	if *format == "json" {
		enc := json.NewEncoder(stdout)
		enc.SetIndent("", "  ")
		return enc.Encode(results)
	}
	tw := tabwriter.NewWriter(stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "flag\tvariant\tvalue\twhy")
	for _, r := range results {
		why := r.Reason
		if r.Rule != "" {
			why += " " + r.Rule
		}
		if r.Bucket >= 0 {
			why += fmt.Sprintf(" (bucket %s%%)", flag.Percent(r.Bucket))
		}
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\n", r.Flag, r.Variant, r.Value, why)
	}
	return tw.Flush()
}

// cleanupCmd lists flags whose job is done: every environment serves the
// same single variant to everyone, or the flag is off everywhere, or it is
// archived. The code that reads them can be simplified.
func cleanupCmd(args []string, stdout, stderr io.Writer) error {
	fs := newFlags("cleanup", stderr, "")
	data := fs.String("data", "flagpole-data", "data directory")
	if err := fs.Parse(args); err != nil {
		return err
	}
	st, err := openExisting(*data)
	if err != nil {
		return err
	}
	tw := tabwriter.NewWriter(stdout, 0, 0, 2, ' ', 0)
	n := 0
	for _, f := range st.Flags() {
		if why := settled(f); why != "" {
			fmt.Fprintf(tw, "%s\t%s\n", f.Key, why)
			n++
		}
	}
	_ = tw.Flush()
	if n == 0 {
		fmt.Fprintln(stdout, "every flag still decides something")
	}
	return nil
}

// settled says why a flag no longer decides anything, or "".
func settled(f *flag.Flag) string {
	if f.Archived {
		return "archived"
	}
	served := map[string]bool{}
	allOff := true
	for _, c := range f.Envs {
		if !c.On {
			served[c.Off] = true
			continue
		}
		allOff = false
		if len(c.Rules) > 0 || c.Fallthrough.Variant == "" {
			return ""
		}
		served[c.Fallthrough.Variant] = true
	}
	if len(served) != 1 {
		return ""
	}
	for v := range served {
		if allOff {
			return "off everywhere, serving " + v
		}
		return "everyone everywhere gets " + v
	}
	return ""
}

func keysCmd(args []string, stdout, stderr io.Writer) error {
	fs := newFlags("keys", stderr, "")
	data := fs.String("data", "flagpole-data", "data directory")
	if err := fs.Parse(args); err != nil {
		return err
	}
	st, err := openExisting(*data)
	if err != nil {
		return err
	}
	for _, e := range st.Envs() {
		fmt.Fprintf(stdout, "%-10s %s\n", e.Key, e.SDKKey)
	}
	return nil
}
