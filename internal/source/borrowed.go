package source

const secureBootOff = "Secure Boot off"

func borrowedLayout(kernel, initrd, initrdName string) Layout {
	layout := debianLayout()
	layout.Kernel, layout.Initrd, layout.InitrdName = kernel, initrd, initrdName
	return layout
}

func signedLayout(shim, grub string, base Layout) Layout {
	base.BootFiles = map[Arch]string{
		ArchBIOS:      "pxelinux.0",
		ArchUEFI64:    "EFI/BOOT/" + shim,
		ArchUEFI64Alt: "EFI/BOOT/" + shim,
	}
	base.GrubConfig = "EFI/BOOT/grub.cfg"
	base.Loaders = []string{shim, grub, "pxelinux.0"}
	return base
}
