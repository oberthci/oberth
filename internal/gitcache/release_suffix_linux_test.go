package gitcache_test

import "testing"

func TestSuffixedReleaseTagsDeliverExactObjects(t *testing.T) {
	for _, version := range []string{"v6.12.111-r4", "v5.15.221-r2", "v2.0.0-rc.2"} {
		t.Run(version, func(t *testing.T) {
			p := newReleaseTagPush(t)
			p.f.Git(t, p.f.Work, "tag", "-a", version, "-m", version, p.tag.CommitSHA)
			p.tag.Name = "refs/tags/" + version
			p.tag.ObjectSHA = p.f.Git(t, p.f.Work, "rev-parse", p.tag.Name)
			delivery, err := p.receive(t, p.tag.Name, p.tag)
			if delivery != nil || err != nil || p.delivered != 1 || p.forgeThen != p.tag.ObjectSHA {
				t.Fatal("suffix tag delivery changed its identity", delivery, err, p.output.String())
			}
		})
	}
}
