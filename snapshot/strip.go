package snapshot

import (
	"k8s.io/apimachinery/pkg/api/meta"
	k8scache "k8s.io/client-go/tools/cache"
)

// lastAppliedAnnotation holds a full copy of the object as last applied by
// kubectl. It is often larger than the rest of the object and is never read here.
const lastAppliedAnnotation = "kubectl.kubernetes.io/last-applied-configuration"

// stripUnusedFields drops metadata the snapshotter never reads, to cut the
// memory used by the watch cache. Objects come fresh from the API decoder and
// are owned by the store, so they are modified in place.
//
// Other annotations are kept: Service annotations configure retry policy and
// API gateway.
func stripUnusedFields(obj interface{}) interface{} {
	accessor, err := meta.Accessor(obj)
	if err != nil {
		// e.g. DeletedFinalStateUnknown tombstones: nothing to strip
		return obj
	}
	accessor.SetManagedFields(nil)
	if annotations := accessor.GetAnnotations(); annotations != nil {
		if _, ok := annotations[lastAppliedAnnotation]; ok {
			delete(annotations, lastAppliedAnnotation)
			accessor.SetAnnotations(annotations)
		}
	}
	return obj
}

// strippingStore applies stripUnusedFields to every object before it is
// stored and pushed to the UndeltaStore's PushFunc.
type strippingStore struct {
	*k8scache.UndeltaStore
}

// newStrippingStore wraps store so that every object is passed through
// stripUnusedFields before store keeps it.
//
// Why: the reflector keeps every Service and Endpoints object in the cluster
// in store for the life of the process. managedFields and the kubectl
// last-applied annotation are often larger than the rest of the object, and
// the snapshotter never reads them, so stripping them cuts that memory.
// client-go's SharedInformer can do this with SetTransform, but
// a plain Reflector writing into an UndeltaStore has no such hook, so the
// store is wrapped instead.
//
// The caller creates store, so it controls the push function and key function.
func newStrippingStore(store *k8scache.UndeltaStore) strippingStore {
	return strippingStore{UndeltaStore: store}
}

func (s strippingStore) Add(obj interface{}) error {
	return s.UndeltaStore.Add(stripUnusedFields(obj))
}

func (s strippingStore) Update(obj interface{}) error {
	return s.UndeltaStore.Update(stripUnusedFields(obj))
}

func (s strippingStore) Replace(list []interface{}, resourceVersion string) error {
	for i, obj := range list {
		list[i] = stripUnusedFields(obj)
	}
	return s.UndeltaStore.Replace(list, resourceVersion)
}
