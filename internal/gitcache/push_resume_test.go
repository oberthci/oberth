package gitcache

import "testing"

func TestResumePushOptionRequestsCI(t *testing.T) {
	for _, options := range [][]string{{"oberth.resume=1"}, {"oberth.run=1", "oberth.resume=1"}, {"oberth.resume=1", "oberth.file=.oberth/check.yaml"}} {
		got, err := ParsePushOptions(options)
		if err != nil || !got.Run {
			t.Fatalf("explicit resume must request CI: %+v %v", got, err)
		}
	}
}

func TestResumePushOptionRejectsContradictions(t *testing.T) {
	for _, options := range [][]string{{"oberth.resume=1", "oberth.run=0"}, {"oberth.run=0", "oberth.resume=1"}, {"oberth.resume=true"}, {"oberth.resume=1", "oberth.resume=1"}} {
		if _, err := ParsePushOptions(options); err == nil {
			t.Fatal("accepted invalid options", options)
		}
	}
}
