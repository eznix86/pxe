# pxe

**Install Linux on another computer over the network, without a USB stick.** Pick an image, press enter, and boot the other computer from the network.

- **Many images:** Debian, Ubuntu Server, Fedora, Rocky Linux, AlmaLinux, Alpine, Arch and openSUSE
- **One program:** no server to set up, and your router stays as it is
- **Live view:** see each computer connect and download
- **Prefill:** set the host name, user, password and SSH key of a Debian install before it starts

```text
  pxe                                   serving debian:13 on 192.0.2.1

  Debian                       debian:13
  › 13        cached 54.0 MB   └─ 00:00:5e:00:53:01  192.0.2.10  UEFI
    12        pull                │
                                  ├─ ✓ connected
  Ubuntu Server                   ├─ ✓ boot loader    966 kB
    26.04 LTS pull                ├─ ✓ kernel        12.2 MB
    24.04 LTS pull                └─ ● installer     ████████░░░░  71%
```

## Install

```sh
curl -fsSL https://raw.githubusercontent.com/eznix86/pxe/main/install.sh | sh
```

For macOS and Linux, on Arm and x64 chips. On Linux, allow `pxe` to use the network boot ports, after each install:

```sh
sudo setcap cap_net_bind_service,cap_net_raw+ep ~/.local/bin/pxe
```

## First steps

1. Run `pxe`, choose an image and press `enter`.
2. Connect the other computer to the same network with a cable.
3. Start it, open its boot menu (often `F12`) and choose network boot.
4. Follow the installer on its screen. It asks before it erases a disk.

## Commands

```sh
pxe                     # open the terminal interface
pxe search ubuntu       # find an image
pxe pull debian:13      # download it
pxe ls                  # see what is downloaded
pxe serve debian:13     # boot other computers with it
pxe serve debian:13 -i  # the same, and answer the installer first
pxe rm debian:13        # delete it
```

## Documentation

- [Images](docs/images.md): what you can install, and what each image needs
- [Boot a computer](docs/boot.md): the terminal interface, prefill, and what to do when a computer does not boot
- [Develop](docs/develop.md): build, test and release

## License

[MIT](LICENSE)
