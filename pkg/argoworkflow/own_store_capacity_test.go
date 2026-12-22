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
	seen := 0
	for _, task := range w.GetTemplateByName("go-tests").DAG.Tasks {
		measured := task.Name == "store-1" || task.Name == "store-3"
		if (task.Template == "store-shard") != measured {
			t.Fatal("smaller reservation escaped the measured shards", task.Name, task.Template)
		}
		if measured {
			seen++
		}
	}
	if seen != 2 {
		t.Fatal("measured store shard missing", seen)
	}
}
