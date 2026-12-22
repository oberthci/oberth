package argoworkflow

import (
	"os"
	"reflect"
	"testing"
)

func TestOwnBuildSizesMeasuredStoreShards(t *testing.T) {
	raw, err := os.ReadFile("../../.oberth/build.yaml")
	if err != nil {
		t.Fatal(err)
	}
	w, err := Decode(raw)
	if err != nil {
		t.Fatal(err)
	}
	native, store := w.GetTemplateByName("go-shard"), w.GetTemplateByName("store-shard")
	if store == nil || store.Container == nil {
		t.Fatal("measured store shards need their own CPU reservation")
	}
	if native.Container.Resources.Requests.Cpu().MilliValue() != 950 || store.Container.Resources.Requests.Cpu().MilliValue() != 500 {
		t.Fatal("store reservation must cover observed use without changing other shards")
	}
	// The native script, inputs, deadlines, memory, mounts and burst limits
	// are identical; only admission CPU and the template name may differ.
	same := store.DeepCopy()
	same.Name = native.Name
	same.Container.Resources.Requests["cpu"] = native.Container.Resources.Requests["cpu"]
	if !reflect.DeepEqual(native, same) {
		t.Fatal("store shards changed more than their CPU reservation")
	}
	want := map[string]bool{"store-1": true, "store-3": true}
	for _, task := range w.GetTemplateByName("go-tests").DAG.Tasks {
		measured := want[task.Name]
		if (task.Template == "store-shard") != measured {
			t.Fatal("smaller reservation escaped the measured shards", task.Name, task.Template)
		}
		delete(want, task.Name)
	}
	if len(want) != 0 {
		t.Fatal("measured store shard missing", want)
	}
}
