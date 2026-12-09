package snapshot

import (
	"context"
	"fmt"
	"net"
	"sort"

	"github.com/ccoveille/go-safecast/v2"
	corev3 "github.com/envoyproxy/go-control-plane/envoy/config/core/v3"
	endpointv3 "github.com/envoyproxy/go-control-plane/envoy/config/endpoint/v3"
	"github.com/envoyproxy/go-control-plane/pkg/cache/types"
	"github.com/envoyproxy/go-control-plane/pkg/cache/v3"
	"github.com/wongnai/xds/meter"
	"github.com/wongnai/xds/snapshot/namer"
	"go.opentelemetry.io/otel/metric"
	"google.golang.org/protobuf/types/known/wrapperspb"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/watch"
	k8scache "k8s.io/client-go/tools/cache"
	"k8s.io/klog/v2"
)

type endpointCacheItem struct {
	version   string
	resources []types.Resource
}

// endpointResourceCache is read and written without locking. Safe because
// every call site lives on the single startEndpoints emit goroutine — the
// reflector calls the UndeltaStore onChange callback serially. If a future
// change calls kubeEndpointToResources from multiple goroutines, this needs
// to grow a mutex.

func (s *Snapshotter) startEndpoints(ctx context.Context) error {
	emit := func() {}

	store := k8scache.NewUndeltaStore(func(v []interface{}) {
		emit()
	}, k8scache.DeletionHandlingMetaNamespaceKeyFunc)

	reflector := k8scache.NewReflector(&k8scache.ListWatch{
		ListWithContextFunc: func(ctx context.Context, options metav1.ListOptions) (runtime.Object, error) {
			return s.client.CoreV1().Endpoints("").List(ctx, options)
		},
		WatchFuncWithContext: func(ctx context.Context, options metav1.ListOptions) (watch.Interface, error) {
			return s.client.CoreV1().Endpoints("").Watch(ctx, options)
		},
	}, &corev1.Endpoints{}, store, s.ResyncPeriod) //nolint:staticcheck // We use deprecated API to support legacy Kubernetes

	var lastSnapshotHash uint64

	emit = func() {
		version := reflector.LastSyncResourceVersion()
		s.kubeEventCounter.Add(ctx, 1, metric.WithAttributes(meter.ResourceAttrKey.String("endpoints")))

		endpoints := sliceToEndpoints(store.List())

		var endpointsResources []types.Resource
		for _, n := range s.namers() {
			endpointsResources = append(endpointsResources, s.kubeEndpointsToResources(endpoints, n)...)
		}

		hash, err := resourcesHash(endpointsResources)
		if err == nil {
			if hash == lastSnapshotHash {
				klog.V(5).Info("new snapshot is equivalent to the previous one")
				return
			}
			lastSnapshotHash = hash
		} else {
			klog.Errorf("fail to hash snapshot: %s", err)
		}

		resourcesByType := resourcesToMap(endpointsResources)
		s.setEndpointResourcesByType(resourcesByType)

		snapshot, err := cache.NewSnapshot(version, resourcesByType)
		if err != nil {
			panic(err)
		}

		s.endpointsCache.SetSnapshot(ctx, "", snapshot)
	}

	reflector.Run(ctx.Done())
	return nil
}

func sliceToEndpoints(s []interface{}) []*corev1.Endpoints { //nolint:staticcheck // We use deprecated API to support legacy Kubernetes
	out := make([]*corev1.Endpoints, len(s)) //nolint:staticcheck
	for i, v := range s {
		out[i] = v.(*corev1.Endpoints) //nolint:staticcheck
	}
	return out
}

// kubeEndpointsToResources convert list of Kubernetes endpoints to Endpoint
// (ClusterLoadAssignment), naming each CLA via n.NameEndpoint so the names
// match the corresponding Cluster names emitted under the same Namer.
func (s *Snapshotter) kubeEndpointsToResources(endpoints []*corev1.Endpoints, n namer.Namer) []types.Resource { //nolint:staticcheck // We use deprecated API to support legacy Kubernetes
	var out []types.Resource

	for _, ep := range endpoints {
		out = append(out, s.kubeEndpointToResources(ep, n)...)
	}

	return out
}

func (s *Snapshotter) kubeEndpointToResources(ep *corev1.Endpoints, n namer.Namer) []types.Resource { //nolint:staticcheck // We use deprecated API to support legacy Kubernetes
	name, err := k8scache.MetaNamespaceKeyFunc(ep)
	if err != nil {
		klog.Errorf("fail to get object key: %s", err)
		return nil
	}
	cacheKey := n.Scope() + ":" + name
	if val, ok := s.endpointResourceCache[cacheKey]; ok && val.version == ep.ResourceVersion {
		return val.resources
	}

	// Kubernetes puts pods whose ports resolve to different numbers (for
	// example a named targetPort bound to different container ports) in
	// separate subsets, so one port name can appear in several subsets. The
	// Cluster refers to the port by name only, so emit one
	// ClusterLoadAssignment per port name with the addresses of every subset.
	// One per subset would give several CLAs the same name, and the snapshot
	// keeps only one resource per name.
	var out []types.Resource
	clas := map[string]*endpointv3.ClusterLoadAssignment{}

	for _, subset := range ep.Subsets {
		for _, port := range subset.Ports {
			// Use the EDS service name kubeServicesToResources gives the Cluster:
			// <name>.<namespace>:<port name>. Kubernetes copies the Service
			// port's name to the Endpoints port, and the name can only be empty
			// when the Service has a single port, so the name (empty or not)
			// identifies the port on both sides.
			claName := n.NameEndpoint(net.JoinHostPort(fmt.Sprintf("%s.%s", ep.Name, ep.Namespace), port.Name))

			cla, ok := clas[claName]
			if !ok {
				cla = &endpointv3.ClusterLoadAssignment{
					ClusterName: claName,
					Endpoints: []*endpointv3.LocalityLbEndpoints{
						{
							LoadBalancingWeight: wrapperspb.UInt32(1),
							Locality:            &corev3.Locality{},
							LbEndpoints:         []*endpointv3.LbEndpoint{},
						},
					},
				}
				clas[claName] = cla
				out = append(out, cla)
			}

			for _, addr := range subset.Addresses {
				hostname := addr.Hostname
				if hostname == "" && addr.TargetRef != nil {
					hostname = fmt.Sprintf("%s.%s", addr.TargetRef.Name, addr.TargetRef.Namespace)
				}
				if hostname == "" && addr.NodeName != nil {
					hostname = *addr.NodeName
				}
				portU32 := safecast.MustConvert[uint32](port.Port)

				cla.Endpoints[0].LbEndpoints = append(cla.Endpoints[0].LbEndpoints, &endpointv3.LbEndpoint{
					HostIdentifier: &endpointv3.LbEndpoint_Endpoint{
						Endpoint: &endpointv3.Endpoint{
							Address: &corev3.Address{
								Address: &corev3.Address_SocketAddress{
									SocketAddress: &corev3.SocketAddress{
										Protocol: corev3.SocketAddress_TCP,
										Address:  addr.IP,
										PortSpecifier: &corev3.SocketAddress_PortValue{
											PortValue: portU32,
										},
									},
								},
							},
							Hostname: hostname,
						},
					},
				})
			}
		}
	}

	// Sort the emitted endpoints, not the Endpoints object (it belongs to the
	// informer store), so the output doesn't depend on the order of subsets
	// and addresses.
	for _, cla := range clas {
		sortLbEndpoints(cla.Endpoints[0].LbEndpoints)
	}

	s.endpointResourceCache[cacheKey] = endpointCacheItem{
		version:   ep.ResourceVersion,
		resources: out,
	}

	return out
}

// sortLbEndpoints orders endpoints by IP address, then by port.
func sortLbEndpoints(endpoints []*endpointv3.LbEndpoint) {
	sort.SliceStable(endpoints, func(i, j int) bool {
		l := endpoints[i].GetEndpoint().GetAddress().GetSocketAddress()
		r := endpoints[j].GetEndpoint().GetAddress().GetSocketAddress()
		if l.GetAddress() != r.GetAddress() {
			return l.GetAddress() < r.GetAddress()
		}
		return l.GetPortValue() < r.GetPortValue()
	})
}
