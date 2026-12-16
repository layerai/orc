package kubernetes_test

import (
	"crypto/rand"
	"strconv"
	"strings"
	"sync"
	"testing"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/kubernetes/fake"
	k8stesting "k8s.io/client-go/testing"

	"github.com/layerai/orc/internal/state"
	"github.com/layerai/orc/internal/statestore/kubernetes"
	"github.com/layerai/orc/internal/statestore/storetest"
)

// apiServer returns a fake clientset whose ConfigMaps keep resourceVersions
// the way the API server does: a new one on every write, and a conflict for
// an update that names an old one. The plain fake's tracker does neither.
func apiServer() *fake.Clientset {
	client := fake.NewClientset()
	gr := schema.GroupResource{Resource: "configmaps"}

	var mu sync.Mutex
	stored := map[string]*corev1.ConfigMap{}
	next := 100

	client.PrependReactor("*", "configmaps", func(action k8stesting.Action) (bool, runtime.Object, error) {
		mu.Lock()
		defer mu.Unlock()

		// Switch on the verb: an update action also satisfies GetAction.
		switch action.GetVerb() {
		case "get":
			a := action.(k8stesting.GetAction)
			cm, ok := stored[a.GetNamespace()+"/"+a.GetName()]
			if !ok {
				return true, nil, apierrors.NewNotFound(gr, a.GetName())
			}
			return true, cm.DeepCopy(), nil

		case "create":
			cm := action.(k8stesting.CreateAction).GetObject().(*corev1.ConfigMap).DeepCopy()
			key := cm.Namespace + "/" + cm.Name
			if _, ok := stored[key]; ok {
				return true, nil, apierrors.NewAlreadyExists(gr, cm.Name)
			}
			next++
			cm.ResourceVersion = strconv.Itoa(next)
			stored[key] = cm
			return true, cm.DeepCopy(), nil

		case "update":
			cm := action.(k8stesting.UpdateAction).GetObject().(*corev1.ConfigMap).DeepCopy()
			key := cm.Namespace + "/" + cm.Name
			cur, ok := stored[key]
			if !ok {
				return true, nil, apierrors.NewNotFound(gr, cm.Name)
			}
			if cur.ResourceVersion != cm.ResourceVersion {
				return true, nil, apierrors.NewConflict(gr, cm.Name, nil)
			}
			next++
			cm.ResourceVersion = strconv.Itoa(next)
			stored[key] = cm
			return true, cm.DeepCopy(), nil
		}

		return true, nil, apierrors.NewMethodNotSupported(gr, action.GetVerb())
	})

	return client
}

func TestKubernetesStore(t *testing.T) {
	storetest.Run(t, func(t *testing.T) (state.Store, func() state.Store) {
		client := apiServer()
		another := func() state.Store {
			return kubernetes.New(&kubernetes.Config{Key: "frostfall"}, client, "orc")
		}
		return another(), another
	})
}

func TestKubernetesStoreRefusesAStateTooLargeForAConfigMap(t *testing.T) {
	s := kubernetes.New(&kubernetes.Config{Key: "frostfall"}, apiServer(), "")

	// Random text compresses little.
	var b strings.Builder
	for range 80000 {
		b.WriteString(rand.Text())
	}
	_, err := s.Write(t.Context(), []byte(b.String()), "")
	if err == nil || !strings.Contains(err.Error(), "more than a ConfigMap holds") {
		t.Fatalf("err = %v", err)
	}
}

func TestKubernetesSettings(t *testing.T) {
	for want, c := range map[string]kubernetes.Config{
		"key is required":                      {},
		"does not make a valid ConfigMap name": {Key: "Frost_fall"},
		"namespace \"Bad\"":                    {Key: "frostfall", Namespace: "Bad"},
	} {
		if err := c.Validate(); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%+v: err = %v, want %q", c, err, want)
		}
	}
}
