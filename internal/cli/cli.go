package cli

import (
	"context"
	"fmt"
	"io"
	"os"
	"strings"
	"text/tabwriter"

	"github.com/mattn/go-isatty"
	"github.com/spf13/cobra"

	"github.com/eznix86/pxe/internal/app"
	"github.com/eznix86/pxe/internal/printable"
	"github.com/eznix86/pxe/internal/tui"
	"github.com/eznix86/pxe/internal/units"
)

func Root(a app.App, version string) *cobra.Command {
	return newRoot(a, version, systemConsole())
}

func newRoot(a app.App, version string, con console) *cobra.Command {
	root := &cobra.Command{
		Use:           "pxe",
		Short:         "Download installer images and boot computers on the network with them",
		Version:       version,
		Args:          cobra.NoArgs,
		SilenceUsage:  true,
		SilenceErrors: true,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if !isatty.IsTerminal(os.Stdout.Fd()) {
				return cmd.Help()
			}
			return tui.Run(cmd.Context(), a)
		},
	}
	root.SetOut(printable.Writer(os.Stdout))
	root.SetErr(printable.Writer(os.Stderr))
	root.AddCommand(search(a), pull(a), list(a), remove(a), serve(a, con))
	return root
}

func table(w io.Writer, header string, rows [][]string) error {
	t := tabwriter.NewWriter(w, 0, 4, 2, ' ', 0)
	_, _ = fmt.Fprintln(t, header)
	for _, r := range rows {
		_, _ = fmt.Fprintln(t, strings.Join(r, "\t"))
	}
	return t.Flush()
}

func warn(w io.Writer, warnings ...string) {
	for _, warning := range warnings {
		if warning != "" {
			_, _ = fmt.Fprintln(w, "warning:", warning)
		}
	}
}

func size(n int64) string {
	if n == 0 {
		return "?"
	}
	return units.Bytes(n)
}

func search(a app.App) *cobra.Command {
	var refresh bool
	cmd := &cobra.Command{
		Use: "search [words]", Short: "List available images",
		RunE: func(cmd *cobra.Command, args []string) error {
			_, problems, err := a.Refresh(cmd.Context(), refresh)
			if err != nil {
				problems = append(problems, "the version list was not saved: "+err.Error())
			}
			warn(cmd.ErrOrStderr(), problems...)
			catalogue, err := a.Images(cmd.Context())
			if err != nil {
				return err
			}
			warn(cmd.ErrOrStderr(), catalogue.Warnings...)
			images := app.Matching(app.Grouped(catalogue.Images), strings.Join(args, " "))
			if len(images) == 0 {
				_, _ = fmt.Fprintln(cmd.OutOrStdout(), "no match")
				return nil
			}
			var rows [][]string
			for _, i := range images {
				state := "pull"
				if i.Cached {
					state = "cached"
				}
				rows = append(rows, []string{i.Ref, i.Latest, size(i.Size), state, strings.Join(i.Notes, ", "), i.Title})
			}
			return table(cmd.OutOrStdout(), "IMAGE\tRELEASE\tSIZE\tSTATE\tNOTES\tDESCRIPTION", rows)
		},
	}
	cmd.Flags().BoolVar(&refresh, "refresh", false, "ask the official servers for versions now")
	return cmd
}

func list(a app.App) *cobra.Command {
	return &cobra.Command{
		Use: "ls", Short: "Show cached images", Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			listing, err := a.Cache.List()
			if err != nil {
				return err
			}
			warn(cmd.ErrOrStderr(), listing.Warnings...)
			var rows [][]string
			for _, i := range listing.Images {
				rows = append(rows, []string{i.Ref, size(i.Size), i.PulledAt.Local().Format("2006-01-02 15:04")})
			}
			return table(cmd.OutOrStdout(), "IMAGE\tSIZE\tPULLED", rows)
		},
	}
}

func remove(a app.App) *cobra.Command {
	return &cobra.Command{
		Use: "rm IMAGE", Short: "Delete an image from the cache", Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := a.Remove(args[0]); err != nil {
				return err
			}
			_, _ = fmt.Fprintln(cmd.OutOrStdout(), "deleted", args[0])
			return nil
		},
	}
}

func pullImage(ctx context.Context, a app.App, ref string, w io.Writer) error {
	next, last, size := 0, int64(0), int64(0)
	result, err := a.Pull(ctx, ref, func(done, total int64) {
		if total <= 0 {
			return
		}
		if done < last || total != size {
			next = 0
		}
		last, size = done, total
		if percent := int(done * 100 / total); percent >= next {
			_, _ = fmt.Fprintf(w, "pulling %s %3d%%  %s of %s\n", ref, percent, units.Bytes(done), units.Bytes(total))
			next = percent/10*10 + 10
		}
	})
	if err != nil {
		return err
	}
	warn(w, result.Warning)
	for _, notice := range result.Notices {
		_, _ = fmt.Fprintln(w, "note:", notice)
	}
	_, _ = fmt.Fprintln(w, ref, "is cached")
	return nil
}

func pull(a app.App) *cobra.Command {
	return &cobra.Command{
		Use: "pull IMAGE", Short: "Download an image into the cache", Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return pullImage(cmd.Context(), a, args[0], cmd.OutOrStdout())
		},
	}
}

func serve(a app.App, con console) *cobra.Command {
	var request prefillRequest
	var iface string
	cmd := &cobra.Command{
		Use: "serve IMAGE", Short: "Boot computers on the network with an image", Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx, out := cmd.Context(), cmd.OutOrStdout()
			request.given = cmd.Flags().Changed
			if err := request.validate(); err != nil {
				return err
			}
			if err := a.Lookup(ctx, args[0]); err != nil {
				return err
			}
			prefill, err := request.prefill(cmd, a, args[0], con)
			if err != nil {
				return err
			}
			image, err := a.Image(args[0])
			if err != nil {
				return err
			}
			if err := pullImage(ctx, a, args[0], out); err != nil {
				return err
			}
			session, err := a.Serve(ctx, args[0], app.ServeOptions{Interface: iface, Prefill: prefill})
			if err != nil {
				return err
			}
			defer session.Close()
			_, _ = fmt.Fprintf(out, "serving %s on %s, press Ctrl-C to stop\n", args[0], session.Address())
			for _, note := range image.Notes {
				warn(out, note)
			}
			if prefill.HasPassword() {
				warn(out, app.PasswordWarning)
			}
			return follow(ctx, session.Events(), &printer{prefilled: !prefill.Empty(), image: image}, out)
		},
	}
	f, answers := cmd.Flags(), &request.answers
	f.StringVar(&iface, "interface", "", "network interface (default: the default route)")
	f.BoolVarP(&request.interactive, "interactive", "i", false, "ask the prefill questions before serving")
	f.BoolVar(&request.password, "password", false, "ask for the password of the user")
	f.StringVar(&answers.Hostname, "hostname", "", "prefill the host name")
	f.StringVar(&answers.User, "user", "", "prefill the user name (disables root login)")
	f.StringVar(&answers.FullName, "full-name", "", "prefill the full name of the user")
	f.StringVar(&answers.SSHKeyFile, "ssh-key", "", "path of an SSH public key for the user")
	f.StringVar(&answers.Locale, "locale", "", "prefill the locale, for example en_US.UTF-8")
	f.StringVar(&answers.Keymap, "keymap", "", "prefill the keyboard layout, for example us")
	f.StringVar(&answers.Timezone, "timezone", "", "prefill the time zone, for example Europe/Paris")
	return cmd
}
