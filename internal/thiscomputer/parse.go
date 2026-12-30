package thiscomputer

import (
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

var appleLayoutName = regexp.MustCompile(`"KeyboardLayout Name" = (?:"([^"]*)"|([^;\s]+));`)

var debianKeymaps = map[string]string{
	"ABC":                "us",
	"U.S.":               "us",
	"US":                 "us",
	"Austrian":           "at",
	"Belgian":            "be",
	"Brazilian - Pro":    "br",
	"Brazilian-ABNT2":    "br",
	"British":            "gb",
	"British-PC":         "gb",
	"Danish":             "dk",
	"Finnish":            "fi",
	"French":             "fr",
	"French - numerical": "fr",
	"French-PC":          "fr",
	"German":             "de",
	"German-DIN-2137":    "de",
	"Italian":            "it",
	"Italian - Pro":      "it",
	"Latin American":     "latam",
	"Norwegian":          "no",
	"Polish Pro":         "pl",
	"Portuguese":         "pt",
	"Spanish":            "es",
	"Spanish - ISO":      "es",
	"Swedish":            "se",
	"Swedish - Pro":      "se",
	"Swiss German":       "ch",
}

func fullName(gecos string) string {
	name, _, _ := strings.Cut(gecos, ",")
	return strings.TrimSpace(name)
}

func chooseKey(paths []string) string {
	for _, preferred := range []string{"id_ed25519.pub", "id_ecdsa.pub", "id_rsa.pub"} {
		if i := slices.IndexFunc(paths, func(p string) bool { return filepath.Base(p) == preferred }); i >= 0 {
			return paths[i]
		}
	}
	if len(paths) == 1 {
		return paths[0]
	}
	return ""
}

func envLocale(getenv func(string) string) string {
	for _, name := range []string{"LC_ALL", "LC_MESSAGES", "LANG"} {
		value := getenv(name)
		language, _, _ := strings.Cut(value, ".")
		if language != "" && language != "C" && language != "POSIX" {
			return value
		}
	}
	return ""
}

func appleLocale(out string) string {
	if locale := firstLine(out); locale != "" {
		return locale + ".UTF-8"
	}
	return ""
}

func appleKeymap(out string) string {
	found := appleLayoutName.FindStringSubmatch(out)
	if found == nil {
		return ""
	}
	return debianKeymaps[found[1]+found[2]]
}

func assigned(file, key string) string {
	var value string
	for line := range strings.Lines(file) {
		if rest, ok := strings.CutPrefix(strings.TrimSpace(line), key+"="); ok {
			value = strings.Trim(rest, `"'`)
		}
	}
	return value
}

func xkbLayout(file string) string {
	layout, _, _ := strings.Cut(assigned(file, "XKBLAYOUT"), ",")
	return layout
}

func zoneFromLink(target string) string {
	_, zone, _ := strings.Cut(target, "zoneinfo/")
	return zone
}

func firstLine(s string) string {
	line, _, _ := strings.Cut(s, "\n")
	return strings.TrimSpace(line)
}
