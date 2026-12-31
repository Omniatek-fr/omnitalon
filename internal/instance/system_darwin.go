package instance

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"sync"
	"syscall"
	"time"
)

const opener = "/usr/bin/open"

// caffeinate is a variable for the tests.
var caffeinate = "/usr/bin/caffeinate"

// KeepAwake prevents the sleep of the Mac until release is called or the program ends, even killed: caffeinate waits for our
// end (-w). The screen may turn off, and the user can still ask for sleep or close the lid.
func KeepAwake() (release func(), err error) {
	cmd := exec.Command(caffeinate, "-i", "-w", strconv.Itoa(os.Getpid()))
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true} // the first Ctrl-C asks for the end of the trial, which takes a moment
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	ended := make(chan error, 1)
	go func() { ended <- cmd.Wait() }()
	select {
	case err := <-ended: // it lasts as long as we do, unless it refused
		return nil, fmt.Errorf("caffeinate: %w", errors.Join(errors.New("ended at once"), err))
	case <-time.After(200 * time.Millisecond):
	}
	return sync.OnceFunc(func() {
		cmd.Process.Kill()
		<-ended
	}), nil
}
