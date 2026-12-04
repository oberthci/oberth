package argojob

import (
	"fmt"
	"io"
	"os"
	"strconv"
)

type holdProcess struct {
	PID   int32  `json:"pid"`
	Start uint64 `json:"start"`
}

func (p holdProcess) valid() bool { return p.PID > 0 && p.Start > 0 }

func (p holdProcess) line() string {
	return fmt.Sprintf("oberth-hold-owner pid=%d start=%d\n", p.PID, p.Start)
}

func (r holdRuntime) publishOwner(streams HoldIO) error {
	if r.socket != "" {
		return nil
	}
	owner, err := holdProcessIdentity(int32(os.Getpid()))
	if err != nil {
		return err
	}
	// This synchronous first stdout line precedes cmd.Start and all authored
	// output. Failure to publish it must prevent authored execution.
	_, err = io.WriteString(streams.Out, owner.line())
	return err
}

func parseHoldProcess(line string) (holdProcess, error) {
	var p holdProcess
	_, err := fmt.Sscanf(line, "oberth-hold-owner pid=%d start=%d\n", &p.PID, &p.Start)
	if err != nil || !p.valid() || p.line() != line {
		return holdProcess{}, fmt.Errorf("hold owner identity unavailable")
	}
	return p, nil
}

func holdOwnerOption(request *holdRequest, option, value string) error {
	switch option {
	case "--owner-pid":
		n, err := strconv.ParseInt(value, 10, 32)
		request.Owner.PID = int32(n)
		return err
	case "--owner-start":
		n, err := strconv.ParseUint(value, 10, 64)
		request.Owner.Start = n
		return err
	default:
		return fmt.Errorf("unknown option %s", option)
	}
}
