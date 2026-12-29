# Develop

You need [mise](https://mise.jdx.dev). It installs Go and the other tools in the right version.

```sh
git clone https://github.com/eznix86/pxe
cd pxe
mise trust
mise install
mise x -- go run ./cmd/pxe
```

`mise install` also sets up the Git hooks. They check the code before each commit, and run the tests of changed packages before each push.

## Tasks

| Command | What it does |
|---|---|
| `mise run test` | run all tests, and test the install script |
| `mise run lint` | check format, modules, `go vet`, `go fix` and lint |
| `mise run fix` | apply what can be fixed by itself |
| `mise run snapshot` | build the release archives in `dist/` |
| `mise run site` | open the homepage and the docs while you edit them |
| `mise run site-check` | check and build the homepage and the docs |

## Layout

| Folder | What it holds |
|---|---|
| `cmd/pxe` | the program |
| `internal/source` | one file for each project, such as Debian or Fedora |
| `internal/cache` | download, check and keep images |
| `internal/boot` | the DHCP, TFTP and HTTP servers, and the boot menus |
| `internal/tui`, `internal/cli` | the terminal interface and the commands |
| `site` | the homepage and the docs pages, with [Astro](https://astro.build), [Tailwind CSS](https://tailwindcss.com) and [Vite+](https://viteplus.dev) |
| `docs` | the guides, for GitHub and the site |

The tests need no internet and no second computer. They boot a simulated one.

## Release

Tag a green `main` and push the tag. GitHub Actions tests, builds, signs and publishes it.

```sh
git tag v0.1.0-rc.1
git push origin v0.1.0-rc.1
```

A tag with `-rc.` becomes a pre-release. To install the newest one:

```sh
curl -fsSL https://raw.githubusercontent.com/eznix86/pxe/main/install.sh | PRERELEASE=true sh
```
