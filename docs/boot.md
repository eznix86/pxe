# Boot a computer

Start serving an image, then start the other computer from the network:

```sh
pxe serve debian:13
```

On the other computer, open the boot menu when it starts. The key is often `F12`, `F11`, `F9` or `Esc`. Choose the entry with "Network", "PXE" or "LAN", and IPv4 if there are two.

`pxe` shows each file as it arrives. When the installer is sent, continue on the screen of the other computer. Then stop `pxe` with `q`, or with Ctrl-C after `pxe serve`.

## The terminal interface

Run `pxe`.

| Key | What it does |
|---|---|
| `↑` `↓` | choose an image |
| `/` | filter, such as `ubuntu` or `cached`. `enter` keeps the filter, `esc` clears it |
| `enter` | serve the image, or stop |
| `p` | download the image |
| `x` | cancel the download |
| `d` | delete the image |
| `e` | prefill the Debian installer |
| `i` | choose the network interface |
| `r` | look for new versions |
| `q` | quit |

`pxe` asks first when stopping would cut off a computer that is downloading.

## Prefill a Debian install

Answer the installer's questions before it starts. Press `e`, or use options:

```sh
pxe serve debian:13 \
  --hostname box \
  --user ann \
  --ssh-key ~/.ssh/id_ed25519.pub
```

| Option | What it sets |
|---|---|
| `--hostname` | the name of the computer |
| `--user`, `--full-name` | your user. It gets `sudo`, and root login is off |
| `--ssh-key` | your public key. It also installs the SSH server |
| `--locale`, `--keymap`, `--timezone` | such as `en_US.UTF-8`, `us` and `Europe/Paris` |

The installer still asks for the password and the disk. Other computers on the network can read these answers while you serve, so `pxe` never puts a password in them.

## When a computer does not boot

| What you see | What to do |
|---|---|
| The computer does not appear in `pxe` | Use a cable, and the same network as `pxe`. Turn on "PXE" or "Network Stack" in its firmware settings |
| It still does not appear | Allow incoming connections for `pxe` in your firewall |
| `port 67/udp is already in use` | Stop the other boot server, such as dnsmasq |
| "no data" next to a file | Check the cable and that the computer is still on |
| A Secure Boot message | Turn Secure Boot off. Alpine and Arch always need this |
| `pxe` uses the wrong network | Press `i`, or use `--interface en0` |

BIOS computers download more slowly than UEFI ones. Connect the computer that runs `pxe` with a cable to make it faster.
