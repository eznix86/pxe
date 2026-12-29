package boot

import (
	"fmt"
	"net/netip"
	"slices"
	"strings"

	"github.com/eznix86/pxe/internal/preseed"
	"github.com/eznix86/pxe/internal/source"
)

const preseedPath = "preseed.cfg"

func rewriter(l source.Layout, http netip.AddrPort, p preseed.Prefill) func(string) (func([]byte) []byte, bool) {
	url := fmt.Sprintf("http://%s/%s", http, preseedPath)
	extra := p.KernelArgs(url)
	grubExtra := p.KernelArgs(url + "/${net_default_mac}")
	return func(name string) (func([]byte) []byte, bool) {
		switch {
		case name == l.GrubConfig:
			return func(b []byte) []byte { return []byte(grubConfig(string(b), http, grubExtra)) }, true
		case strings.HasSuffix(name, ".cfg") && len(extra) > 0:
			return func(b []byte) []byte { return []byte(syslinuxConfig(string(b), extra)) }, true
		default:
			return nil, false
		}
	}
}

const pxelinuxMenu = "pxelinux.cfg/default"

func menus(l source.Layout, http netip.AddrPort) map[string][]byte {
	if l.Menu == nil {
		return nil
	}
	server := fmt.Sprintf("http://%s", http)
	joined := strings.Join(l.Menu.Args, " ")
	args := strings.ReplaceAll(joined, source.ServerPlaceholder, server)
	grubArgs := args
	if l.Modloop != "" {
		byMAC := server + "/" + macSegment + "${net_default_mac}/" + l.Modloop
		grubArgs = strings.ReplaceAll(args, server+"/"+l.Modloop, byMAC)
	}
	grub := fmt.Sprintf("menuentry '%s' {\n\tlinux /%s %s\n\tinitrd /%s\n}\n", l.Menu.Title, l.Kernel, grubArgs, l.Initrd)
	pxelinux := fmt.Sprintf("SAY Press Enter to start: %s\nDEFAULT boot\nPROMPT 1\nTIMEOUT 0\nLABEL boot\n\tLINUX %s\n\tINITRD %s\n\tAPPEND %s\n",
		l.Menu.Title, l.Kernel, l.Initrd, args)
	return map[string][]byte{
		l.GrubConfig: []byte(grubConfig(grub, http, nil)),
		pxelinuxMenu: []byte(pxelinux),
	}
}

func kernelArgs(args, extra []string) []string {
	if len(extra) == 0 {
		return args
	}
	cut := slices.Index(args, "---")
	if cut < 0 {
		cut = len(args)
	}
	before, after := slices.Clone(args[:cut]), args[cut:]
	if slices.Contains(before, "priority=low") {
		extra = slices.DeleteFunc(slices.Clone(extra), isPriority)
	} else {
		before = slices.DeleteFunc(before, isPriority)
	}
	return slices.Concat(before, extra, after)
}

func isPriority(arg string) bool { return strings.HasPrefix(arg, "priority=") }

func indentOf(line string) string {
	return line[:len(line)-len(strings.TrimLeft(line, " \t"))]
}

func grubConfig(original string, http netip.AddrPort, extra []string) string {
	remote := fmt.Sprintf("(http,%s)", http)
	lines := strings.Split(original, "\n")
	out := []string{"insmod http"}
	for i := 0; i < len(lines); i++ {
		fields := strings.Fields(lines[i])
		if len(fields) < 2 || fields[0] != "linux" {
			out = append(out, lines[i])
			continue
		}
		indent, kernel := indentOf(lines[i]), fields[1]
		args := strings.Join(kernelArgs(fields[2:], extra), " ")
		var initrd []string
		if i+1 < len(lines) {
			if next := strings.Fields(lines[i+1]); len(next) == 2 && next[0] == "initrd" {
				initrd, i = next[1:], i+1
			}
		}
		block := []string{"set pxe_loaded=", fmt.Sprintf("if linux %s%s %s; then", remote, rooted(kernel), args)}
		if initrd == nil {
			block = append(block, "  set pxe_loaded=1")
		} else {
			block = append(block, fmt.Sprintf("  if initrd %s%s; then set pxe_loaded=1; fi", remote, rooted(initrd[0])))
		}
		block = append(block, "fi", `if [ -z "$pxe_loaded" ]; then`, fmt.Sprintf("  linux %s %s", kernel, args))
		if initrd != nil {
			block = append(block, "  initrd "+initrd[0])
		}
		block = append(block, "fi")
		for _, b := range block {
			out = append(out, indent+b)
		}
	}
	return strings.Join(out, "\n")
}

func rooted(name string) string { return "/" + strings.TrimPrefix(name, "/") }

func syslinuxConfig(original string, extra []string) string {
	lines := strings.Split(original, "\n")
	for i, line := range lines {
		fields := strings.Fields(line)
		if len(fields) > 1 && strings.EqualFold(fields[0], "append") {
			lines[i] = indentOf(line) + fields[0] + " " + strings.Join(kernelArgs(fields[1:], extra), " ")
		}
	}
	return strings.Join(lines, "\n")
}
