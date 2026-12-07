package installer

import (
	"errors"
	"fmt"
	"io"
	"testing"

	"github.com/oberthci/oberth/internal/publicerr"
)

func TestBundleInspectionKeepsSourceFailure(t *testing.T) {
	t.Parallel()
	source := publicerr.New(publicerr.Forbidden, "Source access is missing.", "Grant source access; retry.", nil)
	inspection := errors.New("incomplete snapshot")
	err := inspectWhileWriting(io.Discard, func(io.Writer) error { return source }, func(in io.Reader) error {
		if _, err := io.Copy(io.Discard, in); !errors.Is(err, source) {
			t.Error("inspector did not observe aborted source", err)
		}
		return inspection
	})
	if !errors.Is(err, source) || errors.Is(err, inspection) || err.Error() != source.Error() {
		t.Fatal("source failure acquired a secondary inspection cause", err)
	}
}

func TestBundleInspectionKeepsInspectorFirstFailure(t *testing.T) {
	t.Parallel()
	inspection := errors.New("invalid snapshot header")
	var source error
	err := inspectWhileWriting(io.Discard, func(out io.Writer) error {
		_, source = out.Write(make([]byte, 64<<10))
		if source == nil {
			return errors.New("inspector did not stop the source")
		}
		return errors.New("source aborted without cause")
	}, func(in io.Reader) error {
		_, _ = io.ReadFull(in, make([]byte, 512))
		return inspection
	})
	if !errors.Is(source, inspection) || !errors.Is(err, inspection) {
		t.Fatal("inspector-first failure lost its cause", source, err)
	}
}

func TestBundleInspectionRejectsInvalidCompleteSource(t *testing.T) {
	t.Parallel()
	inspection := errors.New("invalid complete snapshot")
	err := inspectWhileWriting(io.Discard, func(out io.Writer) error {
		_, err := io.WriteString(out, "complete input")
		return err
	}, func(in io.Reader) error {
		_, _ = io.Copy(io.Discard, in)
		return inspection
	})
	if !errors.Is(err, inspection) {
		t.Fatal("complete source lost inspection failure", err)
	}
}

func TestBackupFailurePreservesForbiddenRefusal(t *testing.T) {
	t.Parallel()
	for _, code := range []publicerr.Code{publicerr.Forbidden, publicerr.InvalidInput, publicerr.Unavailable, publicerr.DatabaseTooLarge} {
		t.Run(string(code), func(t *testing.T) {
			cause := publicerr.New(code, "Source refused.", "Check source access; retry.", nil)
			source := fmt.Errorf("source: %w", cause)
			err := backupFailure("backup", source, "archive.age")
			if !errors.Is(err, cause) {
				t.Fatal("backup lost source cause", err)
			}
			if code == publicerr.Forbidden || code == publicerr.DatabaseTooLarge {
				if err.Error() != publicerr.Classify(cause).Error() {
					t.Fatal("access refusal was wrapped as generic backup failure", err)
				}
				return
			}
			var problem *Problem
			if !errors.As(err, &problem) || problem.Code != "backup" {
				t.Fatal("ordinary failure lost backup context", err)
			}
		})
	}
}
