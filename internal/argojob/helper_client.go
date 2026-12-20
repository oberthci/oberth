package argojob

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"strconv"
	"strings"

	"github.com/oberthci/oberth/internal/assistpatch"
)

func (r holdRuntime) client(ctx context.Context, args []string, streams HoldIO) int {
	if err := protectHoldClient(); err != nil {
		return holdDiagnostic(streams.Err, 125, err)
	}
	request, probe, err := r.clientRequest(args)
	if err != nil {
		return holdDiagnostic(streams.Err, 120, err)
	}
	if request.ReadStdin {
		input, err := ReadHoldInput(ctx, streams.In)
		if err != nil {
			return holdDiagnostic(streams.Err, 120, err)
		}
		request.Stdin = string(input)
	}
	if request.Op == "apply" {
		request.Submission = &assistpatch.Capture{}
		if err := json.NewDecoder(io.LimitReader(streams.In, assistpatch.MaxWire+1)).Decode(request.Submission); err != nil {
			return holdDiagnostic(streams.Err, 120, fmt.Errorf("invalid source patch"))
		}
	}
	conn, err := (&net.Dialer{}).DialContext(ctx, "unix", r.socketName(request.UID))
	if err != nil {
		return finishHoldClient(holdUnavailableFrame(request), streams, probe)
	}
	defer conn.Close()
	done := make(chan struct{})
	defer close(done)
	go func() {
		select {
		case <-ctx.Done():
			_ = conn.Close()
		case <-done:
		}
	}()
	if err = sendHoldRequest(conn, request, streams.In); err != nil {
		return holdDiagnostic(streams.Err, 124, err)
	}
	return readHoldClient(conn, streams, probe)
}

func sendHoldRequest(conn net.Conn, request holdRequest, in io.Reader) error {
	if err := writeHoldFrame(conn, request); err != nil || request.Op != "stage-commit" {
		return err
	}
	return sendCommitArchive(conn, in)
}

func readHoldClient(conn net.Conn, streams HoldIO, probe bool) int {
	for {
		var f holdFrame
		if err := readHoldFrame(conn, &f); err != nil {
			return holdDiagnostic(streams.Err, 124, err)
		}
		switch f.Type {
		case "out", "err":
			if len(f.Data) > 64<<10 {
				return holdDiagnostic(streams.Err, 124, fmt.Errorf("invalid output frame"))
			}
			out := streams.Out
			if f.Type == "err" {
				out = streams.Err
				// Escape authored stderr so it cannot contain a reply prefix.
				f.Data = bytes.ReplaceAll(bytes.ReplaceAll(f.Data, []byte(`\`), []byte(`\\`)), []byte(":"), []byte(`\:`))
			}
			if _, err := out.Write(f.Data); err != nil {
				return 124
			}
		default:
			return finishHoldClient(f, streams, probe)
		}
	}
}
func finishHoldClient(f holdFrame, streams HoldIO, probe bool) int {
	code := holdFrameCode(f)
	if !probe {
		body, _ := json.Marshal(f)
		_, _ = fmt.Fprintln(streams.Err, "oberth-hold:", string(body))
	}
	return code
}

func (r holdRuntime) clientRequest(args []string) (holdRequest, bool, error) {
	request := holdRequest{Version: holdProtocol}
	if len(args) == 0 {
		return request, false, fmt.Errorf("missing operation")
	}
	request.Op = args[0]
	probe := len(args) == 2 && args[1] == "--probe" && args[0] == "status"
	if probe {
		request.UID = r.env("OBERTH_HOLD_POD_UID")
		return request, true, nil
	}
	for i := 1; i < len(args); i++ {
		if args[i] == "--" {
			request.Argv = args[i+1:]
			break
		}
		if i+1 >= len(args) {
			return request, false, fmt.Errorf("missing option value")
		}
		if err := holdClientOption(&request, args[i], args[i+1]); err != nil {
			return request, false, err
		}
		i++
	}
	if !validHoldRequest(request) {
		return request, false, fmt.Errorf("invalid request")
	}
	return request, false, nil
}

func holdClientOption(request *holdRequest, option, value string) error {
	switch option {
	case "--stdin":
		request.ReadStdin = value == "true"
	case "--pod-uid":
		request.UID = value
	case "--timeout-ms":
		n, err := strconv.ParseInt(value, 10, 64)
		if err != nil {
			return err
		}
		request.TimeoutMS = n
	case "--expect-s":
		n, err := strconv.ParseInt(value, 10, 64)
		if err != nil {
			return err
		}
		request.ExpectS = &n
	case "--generation":
		n, err := strconv.ParseInt(value, 10, 64)
		if err != nil {
			return err
		}
		request.Generation = n
	case "--operation-id":
		request.OperationID = value
	case "--fix-sha":
		request.FixSHA = value
	case "--manifest-digest":
		request.ManifestDigest = value
	default:
		return fmt.Errorf("unknown option %s", strings.TrimSpace(option))
	}
	return nil
}

func holdUnavailableFrame(request holdRequest) holdFrame {
	return holdFrame{Type: "closed", Generation: request.Generation, OperationID: request.OperationID, Reason: "hold owner unavailable", Remedy: "Abandon the hold."}
}
