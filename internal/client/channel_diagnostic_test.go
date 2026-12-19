package client

import (
	"io"
	"os"
	"testing"
)

func TestChannelDiagnosticWritesToPollablePipe(t *testing.T) {
	reader, writer, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	defer writer.Close()
	sink := channelDiagnostics(writer)
	if sink == nil {
		t.Fatal("pipe has no diagnostic writer")
	}
	line := "Channel history through event 1 skipped\n"
	if _, err := io.WriteString(sink, line); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	if got, err := io.ReadAll(reader); err != nil || string(got) != line {
		t.Fatalf("diagnostic = %q (%v), want %q", got, err, line)
	}
}
