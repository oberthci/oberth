package main

import (
	"bufio"
	"bytes"
	"fmt"
	"io"
	"strconv"
	"strings"

	"github.com/oberthci/oberth/internal/gitcache"
)

// Native Git writes commands, then push options, then the untouched pack. The
// installed helper fills local session labels that Git did not supply.
// Read lazily: Git must see the server advertisement before sending commands.
type agentPushInput struct {
	io.ReadCloser
	agent  string
	host   string
	reader io.Reader
	err    error
}

func (p *agentPushInput) Read(dst []byte) (int, error) {
	if p.reader == nil && p.err == nil {
		var prefix []byte
		input := bufio.NewReader(p.ReadCloser)
		prefix, p.err = agentPushPrefix(input, p.agent, p.host)
		if p.err == nil {
			p.reader = io.MultiReader(bytes.NewReader(prefix), input)
		}
	}
	if p.err != nil {
		return 0, p.err
	}
	return p.reader.Read(dst)
}

func agentPushPrefix(input io.Reader, agent, host string) ([]byte, error) {
	var prefix bytes.Buffer
	options, noop, err := agentPushCommands(input, &prefix)
	if err != nil || noop {
		return prefix.Bytes(), err
	}
	explicit, explicitHost := false, false
	if options {
		explicit, explicitHost, err = agentPushOptions(input, &prefix)
		if err != nil {
			return nil, err
		}
	}
	if !explicit && agent != "" {
		writeAgentPacket(&prefix, []byte("oberth.agent="+agent))
	}
	if !explicitHost && host != "" {
		writeAgentPacket(&prefix, []byte("oberth.host="+host))
	}
	prefix.WriteString("0000")
	return prefix.Bytes(), nil
}

func agentPushCommands(input io.Reader, prefix *bytes.Buffer) (bool, bool, error) {
	options := false
	for n := 0; ; n++ {
		line, err := agentPacket(input, 4096)
		if err != nil {
			return false, false, err
		}
		if line == nil {
			prefix.WriteString("0000")
			return options, n == 0, nil
		}
		if n == gitcache.MaxUpdates {
			return false, false, flowError("input", nil)
		}
		if n == 0 {
			line, options, err = agentPushCapability(line)
			if err != nil {
				return false, false, err
			}
		}
		writeAgentPacket(prefix, line)
	}
}

func agentPushOptions(input io.Reader, prefix *bytes.Buffer) (bool, bool, error) {
	explicit, host := false, false
	for n := 0; ; n++ {
		line, err := agentPacket(input, 1024)
		if err != nil {
			return false, false, err
		}
		if line == nil {
			break
		}
		if n == 6 {
			return false, false, flowError("input", nil)
		}
		explicit = explicit || bytes.HasPrefix(line, []byte("oberth.agent="))
		host = host || bytes.HasPrefix(line, []byte("oberth.host="))
		writeAgentPacket(prefix, line)
	}

	return explicit, host, nil
}

func agentPacket(input io.Reader, limit int) ([]byte, error) {
	var header [4]byte
	if _, err := io.ReadFull(input, header[:]); err != nil {
		return nil, err
	}
	n, err := strconv.ParseUint(string(header[:]), 16, 16)
	if err != nil || n != 0 && (n < 4 || n > uint64(limit+4)) {
		return nil, flowError("input", nil)
	}
	if n == 0 {
		return nil, nil
	}
	data := make([]byte, int(n)-4)
	_, err = io.ReadFull(input, data)
	return data, err
}

func writeAgentPacket(out *bytes.Buffer, data []byte) {
	_, _ = fmt.Fprintf(out, "%04x%s", len(data)+4, data)
}

func agentPushCapability(line []byte) ([]byte, bool, error) {
	command, capabilities, ok := strings.Cut(string(line), "\x00")
	if !ok {
		return nil, false, flowError("input", nil)
	}
	for _, capability := range strings.Fields(capabilities) {
		if capability == "push-options" {
			return line, true, nil
		}
	}
	return []byte(command + "\x00" + strings.TrimSuffix(capabilities, "\n") + " push-options\n"), false, nil
}
