package snapshot

import (
	"testing"

	"github.com/stretchr/testify/assert"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	k8scache "k8s.io/client-go/tools/cache"
)

func serviceWithNoise() *corev1.Service {
	return &corev1.Service{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "svc",
			Namespace: "default",
			Annotations: map[string]string{
				lastAppliedAnnotation:         `{"big":"json"}`,
				AnnotationRetryableStatusCode: "unavailable",
			},
			ManagedFields: []metav1.ManagedFieldsEntry{{Manager: "kubectl"}},
		},
	}
}

func TestStripUnusedFields(t *testing.T) {
	svc := stripUnusedFields(serviceWithNoise()).(*corev1.Service)

	assert.Nil(t, svc.ManagedFields)
	assert.NotContains(t, svc.Annotations, lastAppliedAnnotation)
	assert.Equal(t, "unavailable", svc.Annotations[AnnotationRetryableStatusCode])
}

func TestStripUnusedFields_NonObject(t *testing.T) {
	tombstone := k8scache.DeletedFinalStateUnknown{Key: "default/svc"}
	assert.Equal(t, tombstone, stripUnusedFields(tombstone))
}

func TestStrippingStore(t *testing.T) {
	var pushed []interface{}
	store := newStrippingStore(k8scache.NewUndeltaStore(func(v []interface{}) {
		pushed = v
	}, k8scache.DeletionHandlingMetaNamespaceKeyFunc))

	assertStripped := func() {
		t.Helper()
		assert.Len(t, pushed, 1)
		svc := pushed[0].(*corev1.Service)
		assert.Nil(t, svc.ManagedFields)
		assert.NotContains(t, svc.Annotations, lastAppliedAnnotation)
	}

	assert.NoError(t, store.Add(serviceWithNoise()))
	assertStripped()
	assert.NoError(t, store.Update(serviceWithNoise()))
	assertStripped()
	assert.NoError(t, store.Replace([]interface{}{serviceWithNoise()}, "1"))
	assertStripped()
}
