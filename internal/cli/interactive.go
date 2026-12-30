package cli

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/spf13/cobra"

	"github.com/eznix86/pxe/internal/answers"
	"github.com/eznix86/pxe/internal/app"
	"github.com/eznix86/pxe/internal/preseed"
	"github.com/eznix86/pxe/internal/thiscomputer"
)

const (
	defaultHostname = "linux-machine"
	refuse          = "-"
	intro           = "Enter keeps the value in brackets, - leaves it empty."
)

var errCancelled = errors.New("cancelled: nothing was served")

type prefillRequest struct {
	answers               app.Answers
	interactive, password bool
	given                 func(flag string) bool
}

func (r prefillRequest) asks() bool { return r.interactive || r.password }

func (r *prefillRequest) validate() error {
	if r.password && r.answers.User == "" && (!r.interactive || r.given("user")) {
		return errors.New("--password needs --user, or -i")
	}
	read, err := r.answers.ReadKey()
	if err != nil {
		return err
	}
	r.answers = read
	flags := r.answers
	if r.interactive && !r.given("user") && (flags.FullName != "" || flags.SSHKeyFile != "") {
		flags.User = "user"
	}
	return app.Check(flags)
}

func (r prefillRequest) prefill(cmd *cobra.Command, a app.App, ref string, con console) (preseed.Prefill, error) {
	if !r.asks() {
		prefill, err := app.Prefill(r.answers)
		if err != nil {
			return preseed.Prefill{}, err
		}
		return prefill, a.CheckPrefill(ref, prefill)
	}
	if err := a.RequirePrefill(ref); err != nil {
		return preseed.Prefill{}, err
	}
	if !con.terminal() {
		return preseed.Prefill{}, errors.New("-i and --password need a terminal")
	}
	if !r.interactive {
		filled := r.answers
		err := ask(cmd.Context(), con, newPrompter(nil, []func() *question{func() *question {
			return passwordQuestion(&filled.Password, true)
		}}))
		if err != nil {
			return preseed.Prefill{}, err
		}
		return app.Prefill(filled)
	}
	return r.interview(cmd, con)
}

func ask(ctx context.Context, con console, p prompter) error {
	final, err := con.run(ctx, p)
	if errors.Is(err, tea.ErrInterrupted) || ctx.Err() != nil {
		return errCancelled
	}
	if err != nil {
		return fmt.Errorf("ask the questions: %w", err)
	}
	if done, ok := final.(prompter); !ok || done.outcome != answered {
		return errCancelled
	}
	return nil
}

func passwordQuestion(into *string, required bool) *question {
	q := &question{label: "Password", hidden: true}
	q.accept = func(typed string) (*question, error) {
		if !required && typed == refuse {
			typed = ""
		}
		if typed == "" {
			if required {
				return nil, errors.New("the password is empty")
			}
			return nil, nil
		}
		return &question{label: "Confirm password", hidden: true, accept: func(again string) (*question, error) {
			if again != typed {
				return q, errors.New("the passwords do not match")
			}
			*into = typed
			return nil, nil
		}}, nil
	}
	return q
}

type topic struct {
	label, flag string
	answer      func(*app.Answers) *string
	saved       func(*answers.Saved) **string
	computer    func(thiscomputer.Facts) string
	alone       func(so app.Answers, value string) app.Answers
	needsUser   bool
}

var topics = []topic{
	{
		label: "Host name", flag: "hostname",
		answer:   func(a *app.Answers) *string { return &a.Hostname },
		saved:    func(s *answers.Saved) **string { return &s.Hostname },
		computer: func(thiscomputer.Facts) string { return defaultHostname },
		alone:    func(_ app.Answers, v string) app.Answers { return app.Answers{Hostname: v} },
	},
	{
		label: "User", flag: "user",
		answer:   func(a *app.Answers) *string { return &a.User },
		saved:    func(s *answers.Saved) **string { return &s.User },
		computer: func(f thiscomputer.Facts) string { return f.User },
		alone: func(so app.Answers, v string) app.Answers {
			return app.Answers{User: v, Password: so.Password, FullName: so.FullName, SSHKey: so.SSHKey, SSHKeyFile: so.SSHKeyFile}
		},
	},
	{
		label: "Full name", flag: "full-name", needsUser: true,
		answer:   func(a *app.Answers) *string { return &a.FullName },
		saved:    func(s *answers.Saved) **string { return &s.FullName },
		computer: func(f thiscomputer.Facts) string { return f.FullName },
		alone: func(so app.Answers, v string) app.Answers {
			return app.Answers{User: so.User, FullName: v}
		},
	},
	{
		label: "SSH public key", flag: "ssh-key", needsUser: true,
		answer:   func(a *app.Answers) *string { return &a.SSHKeyFile },
		saved:    func(s *answers.Saved) **string { return &s.SSHKeyFile },
		computer: func(f thiscomputer.Facts) string { return f.SSHKeyFile },
		alone: func(so app.Answers, v string) app.Answers {
			return app.Answers{User: so.User, SSHKeyFile: v}
		},
	},
	{
		label: "Locale", flag: "locale",
		answer:   func(a *app.Answers) *string { return &a.Locale },
		saved:    func(s *answers.Saved) **string { return &s.Locale },
		computer: func(f thiscomputer.Facts) string { return f.Locale },
		alone:    func(_ app.Answers, v string) app.Answers { return app.Answers{Locale: v} },
	},
	{
		label: "Keyboard", flag: "keymap",
		answer:   func(a *app.Answers) *string { return &a.Keymap },
		saved:    func(s *answers.Saved) **string { return &s.Keymap },
		computer: func(f thiscomputer.Facts) string { return f.Keymap },
		alone:    func(_ app.Answers, v string) app.Answers { return app.Answers{Keymap: v} },
	},
	{
		label: "Time zone", flag: "timezone",
		answer:   func(a *app.Answers) *string { return &a.Timezone },
		saved:    func(s *answers.Saved) **string { return &s.Timezone },
		computer: func(f thiscomputer.Facts) string { return f.Timezone },
		alone:    func(_ app.Answers, v string) app.Answers { return app.Answers{Timezone: v} },
	},
}

type interview struct {
	filled         app.Answers
	before, record answers.Saved
	facts          thiscomputer.Facts
}

func (r prefillRequest) interview(cmd *cobra.Command, con console) (preseed.Prefill, error) {
	before, err := con.saved.Load()
	if err != nil {
		warn(cmd.ErrOrStderr(), "the saved answers could not be read, using this computer's values: "+err.Error())
	}
	in := &interview{filled: r.answers, before: before, record: before, facts: con.computer(cmd.Context())}
	pending := []func() *question{func() *question { return passwordQuestion(&in.filled.Password, false) }}
	for _, t := range topics {
		if r.given(t.flag) {
			in.remember(t, *t.answer(&in.filled))
			continue
		}
		pending = append(pending, func() *question { return in.question(t) })
	}
	if err := ask(cmd.Context(), con, newPrompter([]string{intro}, pending)); err != nil {
		return preseed.Prefill{}, err
	}
	prefill, err := app.Prefill(in.filled)
	if err != nil {
		return preseed.Prefill{}, err
	}
	if err := con.saved.Save(in.record); err != nil {
		warn(cmd.ErrOrStderr(), "the answers were not saved: "+err.Error())
	}
	return prefill, nil
}

func (in *interview) remember(t topic, value string) {
	if value == "" {
		return
	}
	if t.flag == "ssh-key" {
		if info, err := os.Stat(value); err != nil || !info.Mode().IsRegular() {
			return
		}
		if absolute, err := filepath.Abs(value); err == nil {
			value = absolute
		}
	}
	*t.saved(&in.record) = &value
}

func (in *interview) valid(t topic, value string) error {
	return app.Check(t.alone(in.filled, value))
}

func (in *interview) fallback(t topic) string {
	if saved := *t.saved(&in.before); saved != nil {
		if *saved == "" {
			return ""
		}
		if in.valid(t, *saved) == nil {
			return *saved
		}
	}
	if value := t.computer(in.facts); value != "" && in.valid(t, value) == nil {
		return value
	}
	return ""
}

func (in *interview) question(t topic) *question {
	if t.needsUser && in.filled.User == "" {
		return nil
	}
	q := &question{label: t.label, fallback: in.fallback(t)}
	q.accept = func(typed string) (*question, error) {
		value := strings.TrimSpace(typed)
		switch value {
		case "":
			value = q.fallback
		case refuse:
			value = ""
		}
		if t.flag == "ssh-key" {
			value = expandHome(value, in.facts.Home)
		}
		read, err := t.alone(in.filled, value).ReadKey()
		if err != nil {
			return nil, err
		}
		if err := app.Check(read); err != nil {
			return nil, err
		}
		*t.answer(&in.filled) = value
		if t.flag == "ssh-key" {
			in.filled.SSHKey = read.SSHKey
		}
		if strings.TrimSpace(typed) == refuse {
			refused := ""
			*t.saved(&in.record) = &refused
		}
		in.remember(t, value)
		return nil, nil
	}
	return q
}

func expandHome(path, home string) string {
	if rest, ok := strings.CutPrefix(path, "~/"); ok && home != "" {
		return filepath.Join(home, rest)
	}
	return path
}
