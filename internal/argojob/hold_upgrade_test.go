package argojob

import "testing"

func TestUpgradeCarryRequiresHoldProtocol3(t *testing.T) {
	if holdProtocol != 3 {
		t.Fatal("upgrade carries holds (#2679): a protocol change must refuse them again")
	}
}
