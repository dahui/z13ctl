package api

// client_test.go — socket client behaviour against a stub daemon. These cover
// the failure modes that are invisible when the real daemon behaves: a daemon
// that accepts but never replies, and a caller that abandons a subscription.

import (
	"bufio"
	"errors"
	"net"
	"os"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"
)

// stubDaemon listens on the path SocketPath() resolves to and runs handle for
// each connection. It redirects XDG_RUNTIME_DIR, so it must not run in parallel
// with other tests in this package.
func stubDaemon(t *testing.T, handle func(net.Conn)) {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("XDG_RUNTIME_DIR", dir)
	if err := os.MkdirAll(dir+"/voltaire", 0o750); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}
	ln, err := net.Listen("unix", SocketPath())
	if err != nil {
		t.Fatalf("Listen: %v", err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go handle(c)
		}
	}()
}

// shortTimeouts shrinks the package timeouts so deadline tests stay fast.
func shortTimeouts(t *testing.T) {
	t.Helper()
	origDial, origCmd := dialTimeout, commandTimeout
	dialTimeout, commandTimeout = 200*time.Millisecond, 300*time.Millisecond
	t.Cleanup(func() { dialTimeout, commandTimeout = origDial, origCmd })
}

func TestSendCommandReturnsNotHandledWhenDaemonAbsent(t *testing.T) {
	t.Setenv("XDG_RUNTIME_DIR", t.TempDir()) // no socket here
	handled, profile, err := SendProfileGet()
	if handled {
		t.Error("handled = true with no daemon listening, want false so the caller falls back")
	}
	if err != nil {
		t.Errorf("err = %v, want nil (absence is not an error)", err)
	}
	if profile != "" {
		t.Errorf("profile = %q, want empty", profile)
	}
}

// TestSendCommandTimesOutOnSilentDaemon is the regression guard for a CLI hang:
// DialTimeout only bounds connecting, so without a deadline on the connection a
// daemon that accepts and never replies blocks the caller forever.
func TestSendCommandTimesOutOnSilentDaemon(t *testing.T) {
	shortTimeouts(t)
	accepted := make(chan struct{}, 1)
	stubDaemon(t, func(c net.Conn) {
		_ = bufio.NewScanner(c).Scan()
		accepted <- struct{}{}
		// Hold the connection open without replying.
		time.Sleep(30 * time.Second)
		_ = c.Close()
	})

	done := make(chan error, 1)
	go func() {
		_, _, err := SendProfileGet()
		done <- err
	}()

	select {
	case err := <-done:
		if err == nil {
			t.Error("SendProfileGet() = nil error, want a timeout error")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("SendProfileGet() never returned — the connection has no read deadline")
	}
	<-accepted
}

func TestSendCommandSurfacesDaemonError(t *testing.T) {
	stubDaemon(t, func(c net.Conn) {
		_ = bufio.NewScanner(c).Scan()
		_, _ = c.Write([]byte(`{"ok":false,"error":"boom"}` + "\n"))
		_ = c.Close()
	})

	handled, _, err := SendProfileGet()
	if !handled {
		t.Fatal("handled = false, want true when the daemon replied")
	}
	if err == nil || !strings.Contains(err.Error(), "boom") {
		t.Errorf("err = %v, want the daemon's error text", err)
	}
}

func TestSendCommandParsesValue(t *testing.T) {
	stubDaemon(t, func(c net.Conn) {
		_ = bufio.NewScanner(c).Scan()
		_, _ = c.Write([]byte(`{"ok":true,"value":"performance"}` + "\n"))
		_ = c.Close()
	})

	handled, profile, err := SendProfileGet()
	if !handled || err != nil {
		t.Fatalf("SendProfileGet() = %v, %v, want handled with no error", handled, err)
	}
	if profile != "performance" {
		t.Errorf("profile = %q, want \"performance\"", profile)
	}
}

func TestSubscribeStreamsEvents(t *testing.T) {
	stubDaemon(t, func(c net.Conn) {
		_ = bufio.NewScanner(c).Scan()
		_, _ = c.Write([]byte(`{"ok":true}` + "\n"))
		for range 3 {
			_, _ = c.Write([]byte(`{"event":"gui-toggle"}` + "\n"))
		}
	})

	ch, cancel, err := Subscribe([]string{"gui-toggle"})
	if err != nil || ch == nil {
		t.Fatalf("Subscribe() = %v, %v, want a channel", ch, err)
	}
	defer cancel()

	for i := range 3 {
		select {
		case ev := <-ch:
			if ev != "gui-toggle" {
				t.Errorf("event %d = %q, want \"gui-toggle\"", i, ev)
			}
		case <-time.After(3 * time.Second):
			t.Fatalf("timed out waiting for event %d", i)
		}
	}
}

func TestSubscribeRejectsDaemonNack(t *testing.T) {
	stubDaemon(t, func(c net.Conn) {
		_ = bufio.NewScanner(c).Scan()
		_, _ = c.Write([]byte(`{"ok":false,"error":"nope"}` + "\n"))
		_ = c.Close()
	})

	ch, cancel, err := Subscribe([]string{"gui-toggle"})
	if err == nil {
		if cancel != nil {
			cancel()
		}
		t.Fatal("Subscribe() = nil error, want the daemon's rejection")
	}
	if ch != nil {
		t.Error("channel is non-nil on a rejected subscription")
	}
}

// TestSubscribeCancelReleasesAbandonedReader is the regression guard for a
// goroutine leak: a caller that stops reading fills the 8-slot buffer and parks
// the reader in a channel send, where closing the connection cannot reach it.
// cancel() must unblock it so the goroutine exits and the channel closes.
func TestSubscribeCancelReleasesAbandonedReader(t *testing.T) {
	stubDaemon(t, func(c net.Conn) {
		_ = bufio.NewScanner(c).Scan()
		_, _ = c.Write([]byte(`{"ok":true}` + "\n"))
		for {
			if _, err := c.Write([]byte(`{"event":"gui-toggle"}` + "\n")); err != nil {
				return
			}
			time.Sleep(time.Millisecond)
		}
	})

	ch, cancel, err := Subscribe([]string{"gui-toggle"})
	if err != nil || ch == nil {
		t.Fatalf("Subscribe() = %v, %v", ch, err)
	}
	// Deliberately never read: let the buffer fill and park the reader.
	time.Sleep(200 * time.Millisecond)
	cancel()
	cancel() // must be idempotent

	for range 30 {
		time.Sleep(100 * time.Millisecond)
		if !subscribeReaderRunning() {
			return
		}
	}
	t.Error("the Subscribe reader goroutine is still parked after cancel — it leaks")
}

// subscribeReaderRunning reports whether any goroutine is inside Subscribe's
// reader closure.
func subscribeReaderRunning() bool {
	buf := make([]byte, 1<<20)
	n := runtime.Stack(buf, true)
	return strings.Contains(string(buf[:n]), "api.Subscribe.func")
}

// TestIntGettersRejectMalformedValues covers the numeric response parsers. They
// used fmt.Sscan, which stops at the first token — so a daemon reply of
// "80 garbage" was silently accepted as 80, and "" scanned into an untouched
// zero rather than an error. strconv.Atoi makes a malformed reply an error.
func TestIntGettersRejectMalformedValues(t *testing.T) {
	getters := []struct {
		name string
		call func() (bool, int, error)
	}{
		{"batterylimit-get", SendBatteryLimitGet},
	}
	malformed := []string{"80 garbage", "", "eighty", "8.0", "80,"}

	for _, g := range getters {
		for _, value := range malformed {
			t.Run(g.name+"/"+value, func(t *testing.T) {
				reply := `{"ok":true,"value":` + strconv.Quote(value) + "}\n"
				stubDaemon(t, func(c net.Conn) {
					_ = bufio.NewScanner(c).Scan()
					_, _ = c.Write([]byte(reply))
					_ = c.Close()
				})

				handled, got, err := g.call()
				if !handled {
					t.Fatal("handled = false, want true when the daemon replied")
				}
				if err == nil {
					t.Fatalf("%s with value %q = %d, nil; want an error", g.name, value, got)
				}
				if got != 0 {
					t.Errorf("value = %d on error, want 0", got)
				}
			})
		}
	}
}

// TestIntGettersParseValues pins the accepted forms, including the trailing
// newline sysfs values carry.
func TestIntGettersParseValues(t *testing.T) {
	for _, value := range []string{"80", "80\n", " 80 "} {
		t.Run(strconv.Quote(value), func(t *testing.T) {
			reply := `{"ok":true,"value":` + strconv.Quote(value) + "}\n"
			stubDaemon(t, func(c net.Conn) {
				_ = bufio.NewScanner(c).Scan()
				_, _ = c.Write([]byte(reply))
				_ = c.Close()
			})

			handled, got, err := SendBatteryLimitGet()
			if !handled || err != nil {
				t.Fatalf("SendBatteryLimitGet() = %v, %v, want handled with no error", handled, err)
			}
			if got != 80 {
				t.Errorf("limit = %d, want 80", got)
			}
		})
	}
}

// TestUnknownCommandIsDistinguishable pins the version-skew signal a newer
// client needs during an upgrade: the package replaces the binary while the
// old daemon keeps running, so a command added later is answered "unknown
// command". That must be tellable from a command that ran and failed —
// clients with a direct-hardware equivalent fall back on it — while still
// showing the daemon's own wording.
func TestUnknownCommandIsDistinguishable(t *testing.T) {
	stubDaemon(t, func(c net.Conn) {
		_ = bufio.NewScanner(c).Scan()
		_, _ = c.Write([]byte(`{"ok":false,"error":"unknown command: feature"}` + "\n"))
		_ = c.Close()
	})

	handled, err := SendFeatureSet("boot_sound", 1)
	if !handled {
		t.Fatal("handled = false, want true when the daemon replied")
	}
	if !errors.Is(err, ErrUnknownCommand) {
		t.Errorf("errors.Is(err, ErrUnknownCommand) = false for %v, want true", err)
	}
	if !strings.Contains(err.Error(), "unknown command: feature") {
		t.Errorf("err = %v, want the daemon's own wording preserved", err)
	}
}

// TestOrdinaryDaemonErrorIsNotUnknownCommand is the other half: a real
// failure must not be mistaken for version skew, or a client would fall back
// to direct hardware after the daemon already refused the operation.
func TestOrdinaryDaemonErrorIsNotUnknownCommand(t *testing.T) {
	stubDaemon(t, func(c net.Conn) {
		_ = bufio.NewScanner(c).Scan()
		_, _ = c.Write([]byte(`{"ok":false,"error":"setting boot_sound: permission denied"}` + "\n"))
		_ = c.Close()
	})

	_, err := SendFeatureSet("boot_sound", 1)
	if err == nil {
		t.Fatal("err = nil, want the daemon's failure")
	}
	if errors.Is(err, ErrUnknownCommand) {
		t.Errorf("errors.Is(err, ErrUnknownCommand) = true for %v, want false", err)
	}
}

// TestClientReachesDaemonOnLegacySocket pins the other half of the rename
// compatibility story: a pre-2.0 daemon listens only on the z13ctl path, and
// the upgrade window routinely has one still running after the binary is
// replaced. The client must find it there rather than concluding no daemon
// is running and falling back to direct hardware access behind its back.
func TestClientReachesDaemonOnLegacySocket(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("XDG_RUNTIME_DIR", dir)
	legacy := dir + "/z13ctl/z13ctl.sock"
	if err := os.MkdirAll(dir+"/z13ctl", 0o750); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}
	ln, err := net.Listen("unix", legacy)
	if err != nil {
		t.Fatalf("Listen: %v", err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		for {
			c, acceptErr := ln.Accept()
			if acceptErr != nil {
				return
			}
			go func(c net.Conn) {
				_ = bufio.NewScanner(c).Scan()
				_, _ = c.Write([]byte(`{"ok":true,"value":"balanced"}` + "\n"))
				_ = c.Close()
			}(c)
		}
	}()

	handled, profile, err := SendProfileGet()
	if !handled || err != nil {
		t.Fatalf("SendProfileGet() = %v, %v, want handled with no error via the legacy path", handled, err)
	}
	if profile != "balanced" {
		t.Errorf("profile = %q, want \"balanced\"", profile)
	}
}

// TestRespErrRecognisesTheFirmwaresUnknownLimits: the daemon prefixes the
// message ("reading TDP: "), so the match is on the end, and the text a
// caller prints is the daemon's, unchanged.
func TestRespErrRecognisesTheFirmwaresUnknownLimits(t *testing.T) {
	text := "reading TDP: " + LimitsUnknownMessage
	err := respErr(&Response{Error: text})
	if !errors.Is(err, ErrLimitsUnknown) {
		t.Fatalf("%v is not ErrLimitsUnknown", err)
	}
	if err.Error() != text {
		t.Errorf("text = %q, want the daemon's %q", err.Error(), text)
	}
	if errors.Is(respErr(&Response{Error: "reading TDP: permission denied"}), ErrLimitsUnknown) {
		t.Error("an ordinary failure matched")
	}
}
