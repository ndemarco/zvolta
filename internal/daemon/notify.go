package daemon

import (
	"net"
	"os"
)

// sdNotify sends a state such as "READY=1" to systemd. It does nothing when
// the process was not started by a Type=notify unit.
func sdNotify(state string) error {
	path := os.Getenv("NOTIFY_SOCKET")
	if path == "" {
		return nil
	}
	conn, err := net.DialUnix("unixgram", nil, &net.UnixAddr{Name: path, Net: "unixgram"})
	if err != nil {
		return err
	}
	defer conn.Close()
	_, err = conn.Write([]byte(state))
	return err
}

func (d *Daemon) notify(state string) {
	if err := sdNotify(state); err != nil {
		d.Logger.Warn("could not notify systemd", "state", state, "error", err)
	}
}
