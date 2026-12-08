package kubernetes

import (
	"context"
	"testing"
	"time"

	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/utils/ptr"

	"github.com/VargaFoundation/trica/internal/collect/collecttest"
	"github.com/VargaFoundation/trica/internal/reconcile"
	"github.com/VargaFoundation/trica/internal/schema"
	"github.com/VargaFoundation/trica/internal/testdb"
)

// The k3s fixture has the CronJob shop/shop-backup (uid ...026), its Job
// shop-backup-28812340 and that Job's finished pod. These tests add, in
// memory (synthesised, not recorded), more runs of it and a standalone Job.
const cronUID = "00000000-0000-4000-8000-000000000026"

func jobOf(name, uid string, owner bool) *batchv1.Job {
	j := &batchv1.Job{ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: "shop", UID: types.UID(uid)}}
	if owner {
		j.OwnerReferences = []metav1.OwnerReference{{APIVersion: "batch/v1", Kind: "CronJob", Name: "shop-backup", UID: cronUID, Controller: ptr.To(true)}}
	}
	return j
}

func podOf(name, uid, job, jobUID string) *corev1.Pod {
	return &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: "shop", UID: types.UID(uid),
			OwnerReferences: []metav1.OwnerReference{{APIVersion: "batch/v1", Kind: "Job", Name: job, UID: types.UID(jobUID), Controller: ptr.To(true)}}},
		Spec:   corev1.PodSpec{Containers: []corev1.Container{{Name: "c", Image: "registry.example.test/shop/backup:2.1.0"}}},
		Status: corev1.PodStatus{Phase: corev1.PodRunning},
	}
}

// TestCronJobRuns: the runs of a CronJob are not workloads; their pods are
// served by the CronJob. A Job nobody started, or whose CronJob is not in the
// snapshot, stays a `job` workload.
func TestCronJobRuns(t *testing.T) {
	const u = "00000000-0000-4000-8000-0000000009"
	orphan := jobOf("gone-29000000", u+"05", true)
	orphan.OwnerReferences[0].UID = "00000000-0000-4000-8000-0000000009ff" // its CronJob is not in the snapshot
	objs := []runtime.Object{
		jobOf("shop-backup-28812341", u+"01", true),
		podOf("shop-backup-28812341-aaaaa", u+"02", "shop-backup-28812341", u+"01"),
		jobOf("shop-once", u+"03", false),
		podOf("shop-once-bbbbb", u+"04", "shop-once", u+"03"),
		orphan,
	}
	b := collectOne(t, FakeKubernetes(objs...))

	for _, name := range []string{"shop-backup-28812340", "shop-backup-28812341"} {
		if _, ok := b.Lookup("workload/shop/job/" + name); ok {
			t.Errorf("the run %s of a CronJob is a workload", name)
		}
	}
	wantAttrs(t, object(t, b, "workload/shop/cronjob/shop-backup"), map[string]any{"kind": "cronjob"})
	if !relate(b, "served_by", "workload/shop/cronjob/shop-backup", "pod/shop/shop-backup-28812341-aaaaa") {
		t.Error("the running pod of a run is not served by its CronJob")
	}
	wantAttrs(t, object(t, b, "workload/shop/job/shop-once"), map[string]any{"kind": "job"})
	if !relate(b, "served_by", "workload/shop/job/shop-once", "pod/shop/shop-once-bbbbb") {
		t.Error("the pod of a standalone Job is not served by it")
	}
	if _, ok := b.Lookup("workload/shop/job/gone-29000000"); !ok {
		t.Error("a Job whose CronJob is unknown must stay a job workload")
	}
}

// TestCronJobRunsDoNotGrowTheInventory submits two runs to the real engine in
// which the CronJob started different Jobs: no workload is created for the
// new Job, and the CronJob stays the one object.
func TestCronJobRunsDoNotGrowTheInventory(t *testing.T) {
	reg := schema.Builtin()
	st := testdb.New(t)
	now := time.Date(2026, 12, 8, 9, 0, 0, 0, time.UTC)
	eng := &reconcile.Engine{Store: st, Schema: func() *schema.Registry { return reg }, Now: func() time.Time { return now }}

	const u = "00000000-0000-4000-8000-0000000008"
	run := func(job, pod string) map[string]int {
		t.Helper()
		f := FakeKubernetes(jobOf(job, u+"01", true), podOf(pod, u+"02", job, u+"01"))
		c, err := f.Collector(f.Target("lab", "lab-cluster"))
		if err != nil {
			t.Fatal(err)
		}
		for _, b := range collecttest.Run(t, c) {
			if _, err := eng.Apply(context.Background(), b, "", ""); err != nil {
				t.Fatal(err)
			}
		}
		kinds := map[string]int{}
		objs, err := st.AllObjects(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		for _, o := range objs {
			if o.Type == "workload" {
				kind, _ := o.Attrs["kind"].(string)
				kinds[kind]++
				kinds["total"]++
			}
		}
		return kinds
	}
	first := run("shop-backup-28812341", "shop-backup-28812341-aaaaa")
	second := run("shop-backup-28812342", "shop-backup-28812342-bbbbb")
	if first["cronjob"] != 1 {
		t.Fatalf("first run: %v", first)
	}
	if first["job"] != 0 {
		t.Errorf("a run of a CronJob became a workload: %v", first)
	}
	if first["total"] != second["total"] || second["job"] != 0 {
		t.Errorf("a new run of the CronJob changed the workloads: %v then %v", first, second)
	}
}
