package preseed

import (
	"encoding/base64"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"unicode"
)

type Options struct {
	Hostname, User, FullName, SSHKey, Locale, Keymap, Timezone string
}

type Prefill struct{ o Options }

var (
	hostnamePattern = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)
	userPattern     = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,31}$`)
	localePattern   = regexp.MustCompile(`^[a-z]{2,3}(_[A-Z]{2})?(\.UTF-8)?(@[a-z]+)?$`)
	keymapPattern   = regexp.MustCompile(`^[a-z]{2,8}([_-][a-z0-9]+){0,3}$`)
	timezonePattern = regexp.MustCompile(`^[A-Za-z]+(/[A-Za-z0-9_+-]+){0,2}$`)

	keyTypes = []string{"ssh-ed25519", "ssh-rsa", "ecdsa-sha2-nistp256", "ecdsa-sha2-nistp384", "ecdsa-sha2-nistp521", "sk-ssh-ed25519@openssh.com", "sk-ecdsa-sha2-nistp256@openssh.com"}
)

func New(o Options) (Prefill, error) {
	checks := []struct {
		name, value string
		pattern     *regexp.Regexp
	}{
		{"hostname", o.Hostname, hostnamePattern},
		{"user", o.User, userPattern},
		{"locale", o.Locale, localePattern},
		{"keymap", o.Keymap, keymapPattern},
		{"timezone", o.Timezone, timezonePattern},
	}
	for _, c := range checks {
		if c.value != "" && !c.pattern.MatchString(c.value) {
			return Prefill{}, fmt.Errorf("invalid %s %q", c.name, c.value)
		}
	}
	if o.User == "root" {
		return Prefill{}, errors.New("invalid user \"root\": choose a normal user name")
	}
	if strings.ContainsFunc(o.FullName, func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsMark(r) && !unicode.IsDigit(r) && !strings.ContainsRune(" .-", r)
	}) || len(o.FullName) > 100 {
		return Prefill{}, fmt.Errorf("invalid full name %q: use letters, digits, spaces, dots and hyphens", o.FullName)
	}
	if (o.FullName != "" || o.SSHKey != "") && o.User == "" {
		return Prefill{}, errors.New("a full name or an SSH key needs a user name")
	}
	if o.SSHKey != "" {
		key, err := publicKey(o.SSHKey)
		if err != nil {
			return Prefill{}, err
		}
		o.SSHKey = key
	}
	return Prefill{o}, nil
}

func publicKey(line string) (string, error) {
	line = strings.TrimSuffix(strings.TrimSuffix(line, "\n"), "\r")
	invalid := errors.New("invalid SSH public key: expected one line such as \"ssh-ed25519 AAAA...\"")
	if strings.ContainsAny(line, "\r\n\x00") {
		return "", invalid
	}
	fields := strings.Fields(line)
	if len(fields) < 2 || !slices.Contains(keyTypes, fields[0]) {
		return "", invalid
	}
	if _, err := base64.StdEncoding.DecodeString(fields[1]); err != nil {
		return "", invalid
	}
	return fields[0] + " " + fields[1], nil
}

func (p Prefill) Empty() bool { return p.o == Options{} }

func (p Prefill) KernelArgs(url string) []string {
	if p.Empty() {
		return nil
	}
	args := []string{"auto=true", "priority=high", "preseed/url=" + url}
	if p.o.Locale != "" {
		args = append(args, "locale="+p.o.Locale)
	}
	if p.o.Keymap != "" {
		args = append(args, "keymap="+p.o.Keymap)
	}
	if p.o.Hostname != "" {
		args = append(args, "netcfg/get_hostname="+p.o.Hostname, "netcfg/hostname="+p.o.Hostname)
	}
	return args
}

func (p Prefill) Render() []byte {
	var b strings.Builder
	set := func(key, kind, value string) {
		if value != "" {
			fmt.Fprintf(&b, "d-i %s %s %s\n", key, kind, value)
		}
	}
	o := p.o
	set("debian-installer/locale", "string", o.Locale)
	set("keyboard-configuration/xkb-keymap", "select", o.Keymap)
	set("netcfg/get_hostname", "string", o.Hostname)
	set("netcfg/hostname", "string", o.Hostname)
	set("time/zone", "string", o.Timezone)
	if o.User != "" {
		set("passwd/root-login", "boolean", "false")
		set("passwd/username", "string", o.User)
		set("passwd/user-fullname", "string", o.FullName)
	}
	if o.SSHKey != "" {
		set("pkgsel/include", "string", "openssh-server")
		home := "/home/" + o.User
		owner := o.User + ":" + o.User
		set("preseed/late_command", "string", strings.Join([]string{
			"mkdir -p /target" + home + "/.ssh",
			"echo '" + o.SSHKey + "' >> /target" + home + "/.ssh/authorized_keys",
			"in-target chown -R " + owner + " " + home + "/.ssh",
			"in-target chmod 700 " + home + "/.ssh",
			"in-target chmod 600 " + home + "/.ssh/authorized_keys",
		}, " && "))
	}
	return []byte(b.String())
}
