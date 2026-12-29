# Images

An image has a name and a version, such as `debian:13`. List them all, or search:

```sh
pxe search
pxe search fedora
```

`pxe` asks each project once a day which versions exist, so new releases appear by themselves. To ask now, press `r` in the terminal interface or run `pxe search --refresh`.

## What you can install

| Image | What starts | Secure Boot |
|---|---|---|
| `debian` | the Debian installer | signed boot files |
| `ubuntu` | the Ubuntu Server installer | signed boot files |
| `fedora` | the Fedora installer | signed boot files |
| `rocky` | the Rocky Linux installer | signed boot files |
| `alma` | the AlmaLinux installer | signed boot files |
| `opensuse:tumbleweed` | the openSUSE installer | signed boot files |
| `alpine` | Alpine, running from memory | turn it off |
| `arch:latest` | the Arch live system | turn it off |

All images are for x86_64 computers, with UEFI or BIOS.

## What the other computer needs

- **Internet access.** Most of the system comes from the project's own servers during the install.
- **Enough memory.** Ubuntu loads its whole server ISO into memory. Fedora, Rocky Linux, AlmaLinux and Arch also run from memory.

## Where images are kept

| System | Folder |
|---|---|
| macOS | `~/Library/Caches/pxe` |
| Linux | `~/.cache/pxe` |

Set `PXE_CACHE_DIR` to use another folder, such as one on a larger disk:

```sh
PXE_CACHE_DIR=/srv/pxe pxe serve debian:13
```

`pxe` checks for a newer copy each time you serve an image. Without internet, it uses the copy that you have.

## Where images come from

Each file comes from the official server of its project. `pxe` checks the SHA-256 checksum when the project publishes one. When it does not, as for the Ubuntu boot files, `pxe` uses HTTPS only and tells you.
