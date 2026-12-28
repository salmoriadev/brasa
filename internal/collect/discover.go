package collect

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math/rand/v2"
	"net"
	"net/netip"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
)

// Annotations read from the pods. Whoever deploys a service writes them, so
// their values are not trusted.
const (
	AnnotationEnabled = "brasa/enabled"
	AnnotationPort    = "brasa/port"
	AnnotationPath    = "brasa/path"
	AnnotationModule  = "brasa/module"
)

const (
	defaultPort = "6060"
	defaultPath = "/debug/pprof"
	pageSize    = 500
	maxText     = 256
)

// The service name comes from the first of these labels that is set.
var serviceLabels = []string{"app.kubernetes.io/name", "app"}

var (
	pathPattern   = regexp.MustCompile(`^(/[A-Za-z0-9._~-]+)+$`)
	modulePattern = regexp.MustCompile(`^[A-Za-z0-9._~-]+(/[A-Za-z0-9._~-]+)*$`)
)

// PodDiscoverer finds the services through the annotations of their pods. It
// only needs the permission to list pods.
type PodDiscoverer struct {
	Client kubernetes.Interface
	// Namespaces to search. Empty means all of them.
	Namespaces []string
	Log        *slog.Logger
}

// Discover returns one ready pod per service, ordered by service. The pod is
// drawn at random every time, so the cost is shared by the replicas and a new
// leader needs no history. When only some namespaces could be listed, it
// returns both their targets and the error. Pods that did not opt in, or that
// declare something invalid, are not counted in Target.Pods.
func (d *PodDiscoverer) Discover(ctx context.Context) ([]Target, error) {
	namespaces := d.Namespaces
	if len(namespaces) == 0 {
		namespaces = []string{metav1.NamespaceAll}
	}
	candidates := map[string][]Target{}
	var errs []error
	for _, namespace := range namespaces {
		if err := d.list(ctx, namespace, candidates); err != nil {
			errs = append(errs, fmt.Errorf("list pods in namespace %q: %w", namespace, err))
		}
	}
	targets := make([]Target, 0, len(candidates))
	for _, pods := range candidates {
		target := pods[rand.IntN(len(pods))] //nolint:gosec // fairness, not security
		all := make([]Pod, 0, len(pods))
		for _, pod := range pods {
			all = append(all, pod.Pods...)
		}
		target.Pods = all
		targets = append(targets, target)
	}
	slices.SortFunc(targets, func(a, b Target) int { return strings.Compare(a.Service, b.Service) })
	return targets, errors.Join(errs...)
}

func (d *PodDiscoverer) list(ctx context.Context, namespace string, candidates map[string][]Target) error {
	options := metav1.ListOptions{Limit: pageSize, FieldSelector: "status.phase=Running"}
	for {
		page, err := d.Client.CoreV1().Pods(namespace).List(ctx, options)
		if err != nil {
			return err
		}
		for i := range page.Items {
			pod := &page.Items[i]
			if pod.Annotations[AnnotationEnabled] != "true" || !ready(pod) {
				continue
			}
			target, err := targetOf(pod)
			if err != nil {
				d.Log.Warn("pod ignored", "namespace", pod.Namespace, "pod", pod.Name, "error", err)
				continue
			}
			candidates[target.Service] = append(candidates[target.Service], target)
		}
		if page.Continue == "" {
			return nil
		}
		options.Continue = page.Continue
	}
}

func ready(pod *corev1.Pod) bool {
	if pod.DeletionTimestamp != nil || pod.Status.Phase != corev1.PodRunning {
		return false
	}
	return slices.ContainsFunc(pod.Status.Conditions, func(c corev1.PodCondition) bool {
		return c.Type == corev1.PodReady && c.Status == corev1.ConditionTrue
	})
}

// targetOf validates what the pod declares and returns a target with this pod
// only. The address always comes from the
// status of the pod, never from an annotation.
func targetOf(pod *corev1.Pod) (Target, error) {
	if pod.Spec.HostNetwork {
		// Its address is the one of the node, where the port could be of
		// anything, such as the kubelet.
		return Target{}, errors.New("pods on the host network are not collected")
	}
	ip, err := netip.ParseAddr(pod.Status.PodIP)
	if err != nil || !usable(ip) {
		return Target{}, fmt.Errorf("unusable pod address %q", pod.Status.PodIP)
	}
	name := ""
	for _, label := range serviceLabels {
		if name = pod.Labels[label]; name != "" {
			break
		}
	}
	if name == "" {
		return Target{}, fmt.Errorf("no service name in the labels %s", strings.Join(serviceLabels, ", "))
	}
	port, err := parsePort(annotation(pod, AnnotationPort, defaultPort))
	if err != nil {
		return Target{}, err
	}
	root, err := parsePath(annotation(pod, AnnotationPath, defaultPath))
	if err != nil {
		return Target{}, err
	}
	module := pod.Annotations[AnnotationModule]
	if module != "" && (len(module) > maxText || path.Clean(module) != module || !modulePattern.MatchString(module)) {
		return Target{}, fmt.Errorf("invalid annotation %s", AnnotationModule)
	}
	return Target{
		// With the namespace, a pod cannot pass for a service of another one.
		Service:   pod.Namespace + "/" + name,
		Namespace: pod.Namespace,
		Pod:       pod.Name,
		Module:    module,
		BaseURL:   "http://" + net.JoinHostPort(ip.String(), port) + root,
		Pods:      []Pod{{Namespace: pod.Namespace, Name: pod.Name, NodeIP: pod.Status.HostIP}},
	}, nil
}

func annotation(pod *corev1.Pod, name, fallback string) string {
	if value, ok := pod.Annotations[name]; ok {
		return value
	}
	return fallback
}

func parsePort(s string) (string, error) {
	port, err := strconv.ParseUint(s, 10, 16)
	if err != nil || port == 0 {
		return "", fmt.Errorf("invalid annotation %s", AnnotationPort)
	}
	return strconv.FormatUint(port, 10), nil
}

// parsePath accepts plain segments only: no query, fragment, escape, "." or "..".
func parsePath(s string) (string, error) {
	clean := strings.TrimSuffix(s, "/")
	if len(clean) > maxText || !pathPattern.MatchString(clean) || path.Clean(clean) != clean {
		return "", fmt.Errorf("invalid annotation %s", AnnotationPath)
	}
	return clean, nil
}

// usable refuses addresses that cannot be of a pod, such as the loopback of the
// collector or the link-local one where clouds serve credentials.
func usable(ip netip.Addr) bool {
	ip = ip.Unmap()
	return ip.Zone() == "" && ip.IsGlobalUnicast()
}
