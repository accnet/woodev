package platform

import "testing"

func TestParseOSReleaseFixture(t *testing.T) {
	fixture := `NAME="AlmaLinux"
VERSION="9.8 (Emerald Puma)"
ID="almalinux"
VERSION_ID="9.8"
PRETTY_NAME="AlmaLinux 9.8 (Emerald Puma)"
`
	name, ver, pretty := ParseOSRelease(fixture)
	if name != "AlmaLinux" || ver != "9.8" || pretty != "AlmaLinux 9.8 (Emerald Puma)" {
		t.Fatalf("got (%q, %q, %q)", name, ver, pretty)
	}
}

func TestParseWSLFromProcVersion(t *testing.T) {
	wsl2 := "Linux version 6.18.58.1-microsoft-standard-WSL2 (root@build) #1 SMP"
	if ok, v := ParseWSLFromProcVersion(wsl2); !ok || v != 2 {
		t.Fatalf("expected WSL2, got ok=%v v=%d", ok, v)
	}
	native := "Linux version 6.8.0-45-generic (buildd@ubuntu) #45-Ubuntu SMP"
	if ok, v := ParseWSLFromProcVersion(native); ok || v != 0 {
		t.Fatalf("expected non-WSL, got ok=%v v=%d", ok, v)
	}
}

func TestParseProcNetTCPFixture(t *testing.T) {
	fixture := `  sl  local_address rem_address   st tx_queue rx_queue tr tm->when retrnsmt   uid  timeout inode
   0: 00000000:0050 00000000:0000 0A 00000000:00000000 00:00000000 00000000     0        0 12345 1
   1: 0100007F:0CEA 00000000:0000 0A 00000000:00000000 00:00000000 00000000    27        0 12346 1
   2: 0100007F:1F90 0100007F:C001 01 00000000:00000000 00:00000000 00000000  1000        0 12347 1
`
	ports := ParseProcNetTCP(fixture)
	if len(ports) != 2 {
		t.Fatalf("expected 2 LISTEN ports, got %+v", ports)
	}
	if ports[0].Port != 80 || ports[0].Address != "0.0.0.0" {
		t.Errorf("port 0 = %+v, want 80 on 0.0.0.0", ports[0])
	}
	if ports[1].Port != 3306 || ports[1].Address != "127.0.0.1" {
		t.Errorf("port 1 = %+v, want 3306 on 127.0.0.1", ports[1])
	}
}

func TestParseMountFSTypeFixture(t *testing.T) {
	fixture := `29 1 8:48 / / rw,relatime shared:1 - ext4 /dev/sdd rw,discard
64 29 0:46 / /mnt/c rw,noatime - 9p C:\ rw,aname=drvfs
`
	if got := ParseMountFSType(fixture, "/home/accnet/WooDev"); got != "ext4" {
		t.Errorf("expected ext4 for /home, got %q", got)
	}
	if got := ParseMountFSType(fixture, "/mnt/c/Users/dev/WooDev"); got != "9p" {
		t.Errorf("expected 9p for /mnt/c, got %q", got)
	}
}
