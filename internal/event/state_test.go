package event

import (
	"net/netip"
	"testing"
	"time"

	"github.com/eznix86/pxe/internal/source"
)

func reduce(events ...Event) State {
	var s State
	for _, e := range events {
		s = Reduce(s, e)
	}
	return s
}

var (
	ip    = netip.MustParseAddr("192.168.1.56")
	start = time.Unix(1000, 0)
)

func TestAddressFromTheBootRequestLinksTransfersToTheMachine(t *testing.T) {
	s := reduce(
		MachineSeen{MAC: "aa", Arch: source.ArchUEFI64},
		BootOffered{MAC: "aa", IP: ip, Arch: source.ArchUEFI64},
		TransferStarted{ID: 1, IP: ip, Role: RoleInitrd, Total: 1000, Started: start},
		TransferProgress{ID: 1, Done: 250, At: start.Add(time.Second)},
	)
	if len(s.Machines) != 1 {
		t.Fatalf("machines: %+v", s.Machines)
	}
	got := s.Machines[0].Initrd
	left, ok := got.Remaining()
	if got.Status != Active || got.Percent() != 25 || got.Speed != 250 || !ok || left != 3*time.Second {
		t.Fatalf("initrd stage %+v, %s left", got, left)
	}
}

func TestTransferFromAnUnknownAddressShowsTheAddress(t *testing.T) {
	s := reduce(TransferStarted{ID: 1, IP: ip, Role: RoleKernel, Total: 10, Started: start})
	if len(s.Machines) != 1 || s.Machines[0].MAC != "" || s.Machines[0].Key != ip.String() {
		t.Fatalf("machines: %+v", s.Machines)
	}
}

func TestInstallerCountsAsStartedOnlyAfterItFetchesThePreseed(t *testing.T) {
	s := reduce(
		TransferStarted{ID: 1, IP: ip, Role: RoleInitrd, Total: 10, Started: start},
		TransferFinished{ID: 1, At: start},
	)
	if s.Machines[0].Started {
		t.Fatal("started without evidence")
	}
	if !Reduce(s, PreseedFetched{IP: ip}).Machines[0].Started {
		t.Fatal("preseed fetch did not count")
	}
}

func TestAPreseedRequestWithoutAReceivedInitrdChangesNoMachine(t *testing.T) {
	other := netip.MustParseAddr("192.168.1.99")
	before := reduce(BootOffered{MAC: "aa", IP: ip, Arch: source.ArchUEFI64})
	for _, e := range []Event{PreseedFetched{IP: ip}, PreseedFetched{MAC: "aa", IP: other}, PreseedFetched{IP: other}, PreseedFetched{MAC: "bb", IP: other}} {
		after := Reduce(before, e)
		if len(after.Machines) != 1 || after.Machines[0].Started || after.Machines[0].IP != ip {
			t.Errorf("%+v: %+v", e, after.Machines)
		}
	}
}

func TestTheInstallerIsRecognisedByMACAfterItsAddressChanges(t *testing.T) {
	later := netip.MustParseAddr("192.0.2.57")
	s := reduce(
		BootOffered{MAC: "aa", IP: ip, Arch: source.ArchUEFI64},
		TransferStarted{ID: 1, IP: ip, Role: RoleInitrd, Total: 10, Started: start},
		TransferFinished{ID: 1, At: start},
		PreseedFetched{MAC: "aa", IP: later},
	)
	if len(s.Machines) != 1 || !s.Machines[0].Started || s.Machines[0].IP != later {
		t.Fatalf("machines %+v", s.Machines)
	}
}

func TestAnAddressThatMovesToAnotherMachineLeavesItsOldOwner(t *testing.T) {
	s := reduce(
		BootOffered{MAC: "aa", IP: ip, Arch: source.ArchUEFI64},
		BootOffered{MAC: "bb", IP: ip, Arch: source.ArchUEFI64},
		TransferStarted{ID: 1, IP: ip, Role: RoleKernel, Total: 10, Started: start},
	)
	if s.Machines[0].IP.IsValid() || s.Machines[0].Kernel.Status != Pending || s.Machines[1].Kernel.Status != Active {
		t.Fatalf("machines %+v", s.Machines)
	}
}

func TestLateEventsOfATransferFromBeforeARestartAreIgnored(t *testing.T) {
	restarted := reduce(
		BootOffered{MAC: "aa", IP: ip, Arch: source.ArchUEFI64},
		TransferStarted{ID: 1, IP: ip, Path: "linux", Role: RoleKernel, Total: 10, Started: start},
		TransferStarted{ID: 2, IP: ip, Path: "shim", Role: RoleLoader, Total: 10, Started: start},
		MachineSeen{MAC: "aa", Arch: source.ArchUEFI64},
	)
	for _, late := range []Event{TransferProgress{ID: 1, Done: 5, At: start}, TransferFinished{ID: 2, At: start}, TransferAborted{ID: 1, Reason: "late"}} {
		m := Reduce(restarted, late).Machines[0]
		if m.Kernel != (Stage{}) || m.Loader != (Stage{}) {
			t.Errorf("%T changed the new boot: %+v", late, m)
		}
	}
}

func TestBootLoaderStageAddsUpAllLoaderFiles(t *testing.T) {
	s := reduce(
		TransferStarted{ID: 1, IP: ip, Path: "shim", Role: RoleLoader, Total: 10, Started: start},
		TransferFinished{ID: 1, At: start},
		TransferStarted{ID: 2, IP: ip, Path: "grub", Role: RoleLoader, Total: 30, Started: start},
		TransferFinished{ID: 2, At: start},
	)
	if got := s.Machines[0].Loader; got.Status != Done || got.Done != 40 {
		t.Fatalf("loader stage %+v", got)
	}
}

func TestANewBootOfTheSameMachineForgetsTheEarlierProgress(t *testing.T) {
	s := reduce(
		BootOffered{MAC: "aa", IP: ip, Arch: source.ArchUEFI64},
		TransferStarted{ID: 1, IP: ip, Path: "shim", Role: RoleLoader, Total: 10, Started: start},
		TransferFinished{ID: 1, At: start},
		PreseedFetched{IP: ip},
		MachineSeen{MAC: "aa", Arch: source.ArchUEFI64},
	)
	if m := s.Machines[0]; m.Started || m.Loader.Status != Pending || m.IP != ip {
		t.Fatalf("machine %+v", m)
	}
}

func waitingForModloop(mac string, address netip.Addr, id uint64) []Event {
	return []Event{
		BootOffered{MAC: mac, IP: address, Arch: source.ArchUEFI64},
		TransferStarted{ID: id, IP: address, Role: RoleInitrd, Total: 10, Started: start},
		TransferFinished{ID: id, At: start},
	}
}

func TestAModloopFromANewAddressGoesToTheOnlyMachineThatWaitsForIt(t *testing.T) {
	later := netip.MustParseAddr("192.168.1.90")
	s := reduce(append(waitingForModloop("aa", ip, 1), TransferStarted{ID: 2, IP: later, Role: RoleModloop, Total: 10, Started: start})...)
	if len(s.Machines) != 1 || s.Machines[0].IP != later || s.Machines[0].Modloop.Status != Active {
		t.Fatalf("machines %+v", s.Machines)
	}
}

func TestAModloopThatSeveralMachinesCouldHaveAskedForIsGivenToNoneOfThem(t *testing.T) {
	other := netip.MustParseAddr("192.168.1.57")
	before := reduce(append(waitingForModloop("aa", ip, 1), waitingForModloop("bb", other, 2)...)...)
	unknown := netip.MustParseAddr("192.168.1.90")
	after := Reduce(before, TransferStarted{ID: 3, IP: unknown, Role: RoleModloop, Total: 10, Started: start})
	if len(after.Machines) != 2 || after.Machines[0].Modloop.Status != Pending || after.Machines[1].Modloop.Status != Pending {
		t.Fatalf("machines %+v", after.Machines)
	}
	named := Reduce(before, TransferStarted{ID: 3, IP: unknown, MAC: "bb", Role: RoleModloop, Total: 10, Started: start})
	if len(named.Machines) != 2 || named.Machines[1].Modloop.Status != Active || named.Machines[1].IP != unknown {
		t.Fatalf("machines %+v", named.Machines)
	}
}

func TestABIOSMachineThatOnlyNamesItsMACInAMenuLookupIsOneRowWithItsProgress(t *testing.T) {
	s := reduce(
		MachineSeen{MAC: "00:00:5e:00:53:43", Arch: source.ArchBIOS},
		TransferStarted{ID: 1, IP: ip, Path: "pxelinux.0", Role: RoleLoader, Total: 10, Started: start},
		TransferFinished{ID: 1, At: start},
		FileMissing{IP: ip, Proto: TFTP, Path: "pxelinux.cfg/01-00-00-5e-00-53-43"},
		TransferStarted{ID: 2, IP: ip, Path: "linux", Role: RoleKernel, Total: 10, Started: start},
		TransferFinished{ID: 2, At: start},
	)
	if len(s.Machines) != 1 {
		t.Fatalf("machines %+v", s.Machines)
	}
	if m := s.Machines[0]; m.MAC != "00:00:5e:00:53:43" || m.IP != ip || m.Firmware() != "BIOS" || m.Loader.Status != Done || m.Kernel.Status != Done {
		t.Fatalf("machine %+v", m)
	}
}

func TestReduceLeavesTheOldStateUnchanged(t *testing.T) {
	before := reduce(TransferStarted{ID: 1, IP: ip, Role: RoleKernel, Total: 10, Started: start})
	Reduce(before, TransferFinished{ID: 1, At: start})
	if before.Machines[0].Kernel.Status != Active {
		t.Fatalf("old state changed: %+v", before.Machines[0].Kernel)
	}
}
