package preseed

import (
	"fmt"
	"slices"
	"strings"
	"testing"
)

const key = "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIGx5 me@host"

var full = Options{Hostname: "box", User: "ann", FullName: "Ann Lee", SSHKey: key + "\n", Locale: "en_US.UTF-8", Keymap: "us", Timezone: "Indian/Mauritius"}

func TestPreseedAnswersNoDiskQuestionAndNoPasswordThatWasNotGiven(t *testing.T) {
	p, err := New(full)
	if err != nil {
		t.Fatal(err)
	}
	out := string(p.Render()) + strings.Join(p.KernelArgs("http://x/preseed.cfg"), "\n")
	for _, forbidden := range []string{"partman", "passwd/user-password", "passwd/root-password", "priority=critical"} {
		if strings.Contains(out, forbidden) {
			t.Errorf("output contains %q:\n%s", forbidden, out)
		}
	}
}

func TestUserDisablesRootLoginAndKeyInstallsSSHServer(t *testing.T) {
	p, err := New(full)
	if err != nil {
		t.Fatal(err)
	}
	out := string(p.Render())
	for _, want := range []string{
		"d-i passwd/root-login boolean false\n",
		"d-i passwd/username string ann\n",
		"d-i pkgsel/include string openssh-server\n",
		"echo 'ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIGx5' >> /target/home/ann/.ssh/authorized_keys",
		"in-target chown -R ann:ann /home/ann/.ssh",
		"in-target chmod 600 /home/ann/.ssh/authorized_keys",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in:\n%s", want, out)
		}
	}
}

func TestNoPrefillAddsNoKernelArguments(t *testing.T) {
	p, err := New(Options{})
	if err != nil || len(p.KernelArgs("u")) != 0 {
		t.Fatalf("args %v, error %v", p.KernelArgs("u"), err)
	}
}

func TestLocaleKeymapAndHostnameAreOnTheCommandLine(t *testing.T) {
	p, err := New(full)
	if err != nil {
		t.Fatal(err)
	}
	args := p.KernelArgs("http://x/preseed.cfg")
	for _, want := range []string{"locale=en_US.UTF-8", "keymap=us", "netcfg/get_hostname=box", "preseed/url=http://x/preseed.cfg"} {
		if !slices.Contains(args, want) {
			t.Errorf("missing %q in %v", want, args)
		}
	}
}

func TestValuesThatCouldInjectLinesOrArgumentsAreRejected(t *testing.T) {
	cases := map[string]Options{
		"newline in hostname":   {Hostname: "a\nd-i partman/confirm boolean true"},
		"space in hostname":     {Hostname: "a init=/bin/sh"},
		"trailing newline":      {Hostname: "a\n"},
		"quote in user":         {User: "a'; rm -rf /"},
		"root user":             {User: "root"},
		"space in locale":       {Locale: "en_US x=1"},
		"space in keymap":       {Keymap: "us ---"},
		"newline in timezone":   {Timezone: "UTC\nd-i x string y"},
		"newline in full name":  {User: "a", FullName: "A\nd-i x string y"},
		"quote in full name":    {User: "a", FullName: `A "B"`},
		"continuation in name":  {User: "a", FullName: `A \`},
		"second line in key":    {User: "a", SSHKey: key + "\nssh-rsa AAAA"},
		"quote in key":          {User: "a", SSHKey: "ssh-ed25519 AAAA';reboot;'"},
		"private key":           {User: "a", SSHKey: "-----BEGIN OPENSSH PRIVATE KEY-----"},
		"key without user name": {SSHKey: key},
		"password without user": {Password: "s3cret"},
		"newline in password":   {User: "a", Password: "a\nb"},
		"escape in password":    {User: "a", Password: "a\x1bb"},
	}
	for name, o := range cases {
		t.Run(name, func(t *testing.T) {
			if _, err := New(o); err == nil {
				t.Fatal("accepted")
			}
		})
	}
}

func TestARejectedPasswordIsNotRepeatedInTheError(t *testing.T) {
	for _, o := range []Options{{Password: "topsecret"}, {User: "ann", Password: "topsecret\n"}} {
		if _, err := New(o); err == nil || strings.Contains(err.Error(), "topsecret") {
			t.Errorf("error %v", err)
		}
	}
}

func TestThePasswordIsRenderedOnlyAsASaltedSHA512CryptHash(t *testing.T) {
	const password = "correct horse battery"
	render := func() string {
		p, err := New(Options{User: "ann", Password: password})
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(fmt.Sprintf("%+v %#v", p, p), password) || !p.HasPassword() {
			t.Fatal("the plain password was kept")
		}
		out := string(p.Render()) + strings.Join(p.KernelArgs("u"), " ")
		if strings.Contains(out, password) {
			t.Fatalf("plain password in:\n%s", out)
		}
		_, rest, found := strings.Cut(out, "d-i passwd/user-password-crypted password ")
		if !found {
			t.Fatalf("no hash in:\n%s", out)
		}
		hash, _, _ := strings.Cut(rest, "\n")
		return hash
	}
	hash := render()
	fields := strings.Split(hash, "$")
	if len(fields) != 5 || fields[1] != "6" || fields[2] != "rounds=500000" || len(fields[3]) != 16 {
		t.Fatalf("hash %q", hash)
	}
	if got := sha512Crypt(password, fields[3], 500000); got != hash {
		t.Fatalf("the specification gives %q, rendered %q", got, hash)
	}
	if other := render(); other == hash {
		t.Fatal("the salt is not random")
	}
}
