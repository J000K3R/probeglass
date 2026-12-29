//go:build linux

package privdrop

import (
	"fmt"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"syscall"
	"testing"
)

// chown is one lchown the fake kernel was asked to make.
type chown struct {
	path     string
	uid, gid int
}

// fake is a kernel that does nothing and writes down what it was asked to do, in
// order. The sequence cannot be run for real without being root and without
// changing the identity of the process running the tests, and the order is the
// part of it most worth pinning down.
type fake struct {
	calls []string

	want    caps // what getCaps reports
	kept    caps // what setCaps was handed
	umask   int
	chowned []chown

	euidAfter    int
	setuidStuck  bool // setuid "succeeds" and the uid does not move
	errSetgroups error
	errSetCaps   error
	errSetuid    error

	groups      [][]int // what each setgroups was handed
	refuseGroup int     // a group setgroups fails on, when not 0
	socket      bool    // a Docker socket is mounted, and belongs to socketGID
	socketGID   int
	errCanUse   error
}

func (f *fake) kernel() kernel {
	return kernel{
		euid: func() int {
			return f.euidAfter
		},
		mkdirAll: func(string, os.FileMode) error {
			f.calls = append(f.calls, "mkdir")
			return nil
		},
		lchown: func(p string, uid, gid int) error {
			f.calls = append(f.calls, "lchown")
			f.chowned = append(f.chowned, chown{p, uid, gid})
			return nil
		},
		umask: func(m int) int {
			f.calls = append(f.calls, "umask")
			f.umask = m
			return 0
		},
		dockerSocket: func() (int, bool) {
			return f.socketGID, f.socket
		},
		canUse: func(string) error {
			return f.errCanUse
		},
		setgroups: func(groups []int) error {
			f.calls = append(f.calls, "setgroups")
			f.groups = append(f.groups, groups)
			if f.refuseGroup != 0 && slices.Contains(groups, f.refuseGroup) {
				return syscall.EINVAL
			}
			return f.errSetgroups
		},
		setgid: func(int) error {
			f.calls = append(f.calls, "setgid")
			return nil
		},
		setuid: func(uid int) error {
			f.calls = append(f.calls, "setuid")
			if f.errSetuid != nil {
				return f.errSetuid
			}
			// setuid(2) sets every id at once, so a successful call is what makes the
			// verification below see the new uid. setuidStuck is the case the kernel
			// does not have: it reports success and the uid stays where it was.
			if !f.setuidStuck {
				f.euidAfter = uid
			}
			return nil
		},
		getCaps: func() (caps, error) {
			f.calls = append(f.calls, "getcaps")
			return f.want, nil
		},
		keepCaps: func(on bool) error {
			f.calls = append(f.calls, fmt.Sprintf("keepcaps=%v", on))
			return nil
		},
		setCaps: func(c caps) error {
			f.calls = append(f.calls, "setcaps")
			f.kept = c
			return f.errSetCaps
		},
	}
}

// capsWithRaw is a container started with one capability: NET_RAW is bit 13, and
// holding it in both the permitted and the effective set is what --cap-add leaves
// behind for a root process.
func capsWithRaw() caps {
	c := caps{hdr: capHeader{version: linuxCapabilityVersion3}}
	c.data[0].permitted = 1 << 13
	c.data[0].effective = 1 << 13
	c.data[0].inheritable = 1 << 13
	return c
}

// TestApplyToOrder is the guard on the one thing that cannot be seen by reading a
// single line of the code: that ownership is taken before root is given up, that
// the capabilities are read before the change removes them, and that the group goes
// before the user.
func TestApplyToOrder(t *testing.T) {
	dir := t.TempDir()
	f := &fake{want: capsWithRaw()}

	rep, err := applyTo(Options{DataDir: dir}, Settings{UID: 1000, GID: 1001, Umask: 0o022}, f.kernel())
	if err != nil {
		t.Fatalf("applyTo: %v", err)
	}
	if !rep.Applied {
		t.Errorf("Report.Applied = false, want true: %+v", rep)
	}

	want := []string{"umask", "mkdir", "lchown", "getcaps", "keepcaps=true",
		"setgroups", "setgid", "setuid", "keepcaps=false", "setcaps"}
	if strings.Join(f.calls, " ") != strings.Join(want, " ") {
		t.Errorf("the sequence was\n  %v\nwant\n  %v", f.calls, want)
	}
	if f.umask != 0o022 {
		t.Errorf("umask = %04o, want 022", f.umask)
	}
	if len(f.chowned) != 1 || f.chowned[0].uid != 1000 || f.chowned[0].gid != 1001 {
		t.Errorf("chowned %v, want the data directory handed to 1000:1001", f.chowned)
	}
	if rep.UID != 1000 || rep.GID != 1001 {
		t.Errorf("Report says %d:%d, want the identity that was asked for", rep.UID, rep.GID)
	}
}

// TestApplyToKeepsTheCapabilities: the effective set is what a raw socket is
// opened with, and the kernel clears it when the uid becomes non-zero. What comes
// back has to be what the container was granted, or a ping sensor stops working
// with nothing anywhere saying why.
func TestApplyToKeepsTheCapabilities(t *testing.T) {
	f := &fake{want: capsWithRaw()}
	if _, err := applyTo(Options{DataDir: t.TempDir()}, Settings{UID: 500, GID: 500, Umask: 0o022}, f.kernel()); err != nil {
		t.Fatalf("applyTo: %v", err)
	}
	if got := f.kept.data[0].effective; got != 1<<13 {
		t.Errorf("effective = %#x, want NET_RAW back", got)
	}
	if got := f.kept.data[0].inheritable; got != 1<<13 {
		t.Errorf("inheritable = %#x, want what was there before", got)
	}
}

// TestApplyToWarnsWhenTheCapabilitiesAreLost: a watchdog that refuses to start
// because one sensor type lost a capability is the worse trade. It says so and
// carries on.
func TestApplyToWarnsWhenTheCapabilitiesAreLost(t *testing.T) {
	f := &fake{want: capsWithRaw(), errSetCaps: syscall.EPERM}
	rep, err := applyTo(Options{DataDir: t.TempDir()}, Settings{UID: 500, GID: 500, Umask: 0o022}, f.kernel())
	if err != nil {
		t.Fatalf("applyTo: %v, want the run to continue without the capability", err)
	}
	if !strings.Contains(strings.Join(rep.LostCaps, " "), "cap_net_raw") {
		t.Errorf("Report.LostCaps = %v, want the capability that was lost named", rep.LostCaps)
	}
}

// TestApplyToRefusesToStayRoot: setuid either changes every id or none of them, so
// finding ourselves still root afterwards means it did not happen. Refusing is the
// only safe reading of that.
func TestApplyToRefusesToStayRoot(t *testing.T) {
	f := &fake{want: capsWithRaw()}
	f.setuidStuck = true // the syscall "succeeds" and the uid does not move
	_, err := applyTo(Options{DataDir: t.TempDir()}, Settings{UID: 500, GID: 500, Umask: 0o022}, f.kernel())
	if err == nil || !strings.Contains(err.Error(), "refusing to run as root") {
		t.Fatalf("applyTo: %v, want a refusal to carry on as root", err)
	}
}

// TestApplyToStopsWhenTheUserCannotBeChanged: the failure to drop is fatal, and it
// names the namespace case, because that is what it usually is.
func TestApplyToStopsWhenTheUserCannotBeChanged(t *testing.T) {
	f := &fake{want: capsWithRaw(), errSetuid: syscall.EINVAL}
	_, err := applyTo(Options{DataDir: t.TempDir()}, Settings{UID: 1000, GID: 1000, Umask: 0o022}, f.kernel())
	if err == nil || !strings.Contains(err.Error(), "user namespace") {
		t.Fatalf("applyTo: %v, want a refusal that names the likely cause", err)
	}
}

// TestApplyToCarriesOnWithoutTheSupplementaryGroup: a user namespace that denies
// setgroups is not a reason to refuse to run. The primary group is what decides
// file access, and that one is set next.
func TestApplyToCarriesOnWithoutTheSupplementaryGroup(t *testing.T) {
	f := &fake{want: capsWithRaw(), errSetgroups: syscall.EPERM}
	rep, err := applyTo(Options{DataDir: t.TempDir()}, Settings{UID: 500, GID: 500, Umask: 0o022}, f.kernel())
	if err != nil {
		t.Fatalf("applyTo: %v, want it to continue with the primary group alone", err)
	}
	if !rep.Applied {
		t.Error("Report.Applied = false, want the drop to have happened")
	}
}

func TestApplyToRefusesADirectoryItCannotHandOver(t *testing.T) {
	f := &fake{want: capsWithRaw()}
	// The fake kernel reports that it created the directory; the walk then finds
	// that it is not there, which is what a read-only mount looks like.
	if _, err := applyTo(Options{DataDir: "/nonexistent/definitely/not/here"},
		Settings{UID: 500, GID: 500, Umask: 0o022}, f.kernel()); err == nil {
		t.Fatal("want an error for a data directory that cannot be listed")
	}
}

func TestCapsLostNamesWhatMatters(t *testing.T) {
	c := caps{}
	c.data[0].permitted = 1<<13 | 1<<0 | 1<<31
	c.data[1].permitted = 1 << 3 // capability 35, which has no name in the table
	got := strings.Join(c.lost(), " ")
	for _, want := range []string{"cap_net_raw", "cap_chown", "cap_setfcap", "cap_35"} {
		if !strings.Contains(got, want) {
			t.Errorf("lost() = %q, want %s in it", got, want)
		}
	}
}

// TestKeepGivesUpEverythingButTheNetworkCapabilities is the guard on the drop
// itself. A container started with Docker's default set holds SETUID; carried
// across the user change, it would let the daemon become root again with a
// single call, and the drop would be for show.
func TestKeepGivesUpEverythingButTheNetworkCapabilities(t *testing.T) {
	c := caps{hdr: capHeader{version: linuxCapabilityVersion3}}
	// chown, dac_override, fowner, kill, setgid, setuid, net_bind_service, net_raw
	all := uint32(1<<0 | 1<<1 | 1<<3 | 1<<5 | 1<<6 | 1<<7 | 1<<10 | 1<<13)
	c.data[0].permitted, c.data[0].effective, c.data[0].inheritable = all, all, all
	c.data[1].permitted = 1 << 3

	got := c.keep()
	if got.data[0].permitted != 1<<10|1<<13 || got.data[0].effective != 1<<10|1<<13 {
		t.Errorf("kept permitted %#x effective %#x, want only net_bind_service and net_raw",
			got.data[0].permitted, got.data[0].effective)
	}
	if got.data[0].inheritable != 1<<10|1<<13 {
		t.Errorf("kept inheritable %#x, want only net_bind_service and net_raw", got.data[0].inheritable)
	}
	if got.data[1].permitted != 0 || got.data[1].effective != 0 {
		t.Errorf("kept capabilities above 31: %#x", got.data[1].permitted)
	}
}

// The Docker socket.
//
// A mounted socket belongs to root and to a group whose number is the host's
// business. The daemon keeps that one group, and nothing else, across the drop.

const (
	dockerGroupKept    = "the Docker socket is mounted: keeping its group"
	dockerSocketClosed = "the Docker socket is mounted, but this process may not use it"
)

func applyWithSocket(t *testing.T, f *fake, gid int) (Report, string) {
	t.Helper()
	var log strings.Builder
	rep, err := applyTo(Options{DataDir: t.TempDir(), Logger: slog.New(slog.NewTextHandler(&log, nil))},
		Settings{UID: 500, GID: gid, Umask: 0o022}, f.kernel())
	if err != nil {
		t.Fatalf("applyTo: %v", err)
	}
	if !rep.Applied {
		t.Fatalf("Report.Applied = false, want the drop to have happened: %+v", rep)
	}
	return rep, log.String()
}

func TestApplyToKeepsTheGroupOfAMountedDockerSocket(t *testing.T) {
	// 0 is a host without a docker group, where the socket belongs to root:root.
	for _, socketGID := range []int{281, 0} {
		f := &fake{want: capsWithRaw(), socket: true, socketGID: socketGID}
		_, log := applyWithSocket(t, f, 500)
		if want := [][]int{{500, socketGID}}; !reflect.DeepEqual(f.groups, want) {
			t.Errorf("setgroups %v, want %v", f.groups, want)
		}
		if want := fmt.Sprintf("group=%d", socketGID); !strings.Contains(log, dockerGroupKept) || !strings.Contains(log, want) {
			t.Errorf("the log does not say that group %d was kept:\n%s", socketGID, log)
		}
		if strings.Contains(log, "level=WARN") {
			t.Errorf("a warning although the socket can be used:\n%s", log)
		}
	}
}

func TestApplyToAddsNoGroupWithoutAReason(t *testing.T) {
	for name, tc := range map[string]struct {
		f   *fake
		gid int
	}{
		"no socket mounted":         {&fake{}, 500},
		"PGID is the group already": {&fake{socket: true, socketGID: 281}, 281},
	} {
		tc.f.want = capsWithRaw()
		_, log := applyWithSocket(t, tc.f, tc.gid)
		if want := [][]int{{tc.gid}}; !reflect.DeepEqual(tc.f.groups, want) {
			t.Errorf("%s: setgroups %v, want %v", name, tc.f.groups, want)
		}
		if strings.Contains(log, "Docker") {
			t.Errorf("%s: the log talks about Docker:\n%s", name, log)
		}
	}
}

// TestApplyToSaysWhenTheDockerSocketStaysClosed: a socket only its owner may use,
// or one from outside this user namespace. The group does not help, and the log
// must not claim that it did.
func TestApplyToSaysWhenTheDockerSocketStaysClosed(t *testing.T) {
	f := &fake{want: capsWithRaw(), socket: true, socketGID: 281, errCanUse: syscall.EACCES}
	_, log := applyWithSocket(t, f, 500)
	if !strings.Contains(log, "level=WARN") || !strings.Contains(log, dockerSocketClosed) {
		t.Errorf("no warning about a socket that cannot be used:\n%s", log)
	}
	if strings.Contains(log, dockerGroupKept) {
		t.Errorf("the log claims that the socket can be used:\n%s", log)
	}
}

// TestApplyToDropsRootsGroupsWhenTheSocketGroupIsRefused: a group the kernel will
// not take must not leave root's own groups in place.
func TestApplyToDropsRootsGroupsWhenTheSocketGroupIsRefused(t *testing.T) {
	f := &fake{want: capsWithRaw(), socket: true, socketGID: 281, refuseGroup: 281, errCanUse: syscall.EACCES}
	_, log := applyWithSocket(t, f, 500)
	if want := [][]int{{500, 281}, {500}}; !reflect.DeepEqual(f.groups, want) {
		t.Errorf("setgroups %v, want %v", f.groups, want)
	}
	if !strings.Contains(log, dockerSocketClosed) {
		t.Errorf("no warning about a socket that cannot be used:\n%s", log)
	}
}

func TestMountedSocket(t *testing.T) {
	// Short: a unix socket's path has to fit into about a hundred bytes.
	dir, err := os.MkdirTemp("", "pg")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	if dir, err = filepath.EvalSymlinks(dir); err != nil {
		t.Fatal(err)
	}
	sock := filepath.Join(dir, "docker.sock")
	l, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = l.Close() })
	file := filepath.Join(dir, "file")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	// /var/run is a link to /run in many images; the kernel lists the real path.
	link := filepath.Join(dir, "run")
	if err := os.Symlink(dir, link); err != nil {
		t.Fatal(err)
	}

	info := func(points ...string) string {
		p := filepath.Join(t.TempDir(), "mountinfo")
		text := "21 1 0:20 / / rw - overlay overlay rw\n"
		for _, point := range points {
			text += "36 21 0:25 /docker.sock " + point + " ro,nosuid - tmpfs tmpfs rw\n"
		}
		if err := os.WriteFile(p, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
		return p
	}

	for name, tc := range map[string]struct {
		path, mountInfo string
		want            bool
	}{
		"mounted":                    {sock, info(sock), true},
		"mounted, through a link":    {filepath.Join(link, "docker.sock"), info(sock), true},
		"on a host, nothing mounted": {sock, info(), false},
		"only its directory mounted": {sock, info(dir), false},
		"a file instead of a socket": {file, info(file), false},
		"no such path":               {filepath.Join(dir, "none"), info(sock), false},
		"mounts cannot be read":      {sock, filepath.Join(dir, "none"), false},
	} {
		gid, ok := mountedSocket(tc.path, tc.mountInfo)
		if ok != tc.want {
			t.Errorf("%s: %v, want %v", name, ok, tc.want)
		}
		if ok && gid != os.Getegid() {
			t.Errorf("%s: group %d, want %d", name, gid, os.Getegid())
		}
	}
}
