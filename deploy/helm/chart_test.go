// Package helm checks the manifests that the chart produces. It only runs
// "helm template", which does not contact any cluster.
package helm

import (
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	appsv1 "k8s.io/api/apps/v1"
	networkingv1 "k8s.io/api/networking/v1"
	policyv1 "k8s.io/api/policy/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/serializer"
	"k8s.io/client-go/kubernetes/scheme"
)

// decode reads the manifests strictly: an unknown field is an error.
func decode(t *testing.T, manifests string) []runtime.Object {
	t.Helper()
	decoder := serializer.NewCodecFactory(scheme.Scheme, serializer.EnableStrict).UniversalDeserializer()
	var objects []runtime.Object
	for document := range strings.SplitSeq(manifests, "\n---") {
		if strings.TrimSpace(document) == "" || strings.TrimSpace(document) == "---" {
			continue
		}
		object, _, err := decoder.Decode([]byte(document), nil, nil)
		if err != nil {
			t.Fatalf("%v in:\n%s", err, document)
		}
		objects = append(objects, object)
	}
	return objects
}

func render(t *testing.T, args ...string) []runtime.Object {
	t.Helper()
	if _, err := exec.LookPath("helm"); err != nil {
		t.Skip("helm is not installed, so the chart was not checked")
	}
	// Reading the chart here makes "go test" run again when it changes. The cache
	// does not know which files helm opens.
	if err := filepath.WalkDir("brasa-collector", func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		_, err = os.ReadFile(path) //nolint:gosec // files of this repository
		return err
	}); err != nil {
		t.Fatal(err)
	}
	args = append([]string{"template", "test", "brasa-collector", "--namespace", "brasa"}, args...)
	command := exec.CommandContext(t.Context(), "helm", args...)
	// No access to any configured cluster.
	command.Env = append(os.Environ(), "KUBECONFIG="+os.DevNull)
	var stderr strings.Builder
	command.Stderr = &stderr
	out, err := command.Output()
	if err != nil {
		t.Fatalf("%v: %s", err, stderr.String())
	}
	return decode(t, string(out))
}

func find[T runtime.Object](objects []runtime.Object) []T {
	var found []T
	for _, object := range objects {
		if o, ok := object.(T); ok {
			found = append(found, o)
		}
	}
	return found
}

func TestDeploymentIsRestricted(t *testing.T) {
	t.Parallel()
	objects := render(t)
	deployments := find[*appsv1.Deployment](objects)
	if len(deployments) != 1 || *deployments[0].Spec.Replicas != 2 {
		t.Fatalf("%d deployments, or not two replicas", len(deployments))
	}
	pod := deployments[0].Spec.Template.Spec
	if s := pod.SecurityContext; !*s.RunAsNonRoot || s.SeccompProfile.Type != "RuntimeDefault" {
		t.Errorf("pod security context %+v", s)
	}
	if pod.HostNetwork || pod.HostPID || len(pod.Volumes) > 0 || len(pod.Containers) != 1 {
		t.Error("the pod has more than it needs")
	}
	c := pod.Containers[0]
	if s := c.SecurityContext; *s.AllowPrivilegeEscalation || !*s.ReadOnlyRootFilesystem || !slices.Contains(s.Capabilities.Drop, "ALL") {
		t.Errorf("container security context %+v", s)
	}
	if c.Resources.Limits.Cpu().IsZero() || c.Resources.Limits.Memory().IsZero() || c.Resources.Requests.Memory().IsZero() {
		t.Errorf("resources %+v", c.Resources)
	}
	if budgets := find[*policyv1.PodDisruptionBudget](objects); len(budgets) != 1 {
		t.Errorf("%d disruption budgets", len(budgets))
	}
}

func TestStorageForTestsIsATemporaryVolume(t *testing.T) {
	t.Parallel()
	pod := find[*appsv1.Deployment](render(t, "--set", "testStorage=true"))[0].Spec.Template.Spec
	if len(pod.Volumes) != 1 || pod.Volumes[0].EmptyDir == nil || len(pod.Containers[0].VolumeMounts) != 1 ||
		!slices.Contains(pod.Containers[0].Args, "-test-storage="+pod.Containers[0].VolumeMounts[0].MountPath) {
		t.Errorf("volumes %+v, container %+v", pod.Volumes, pod.Containers[0])
	}
}

func TestPermissionsAreMinimal(t *testing.T) {
	t.Parallel()
	describe := func(rules []rbacv1.PolicyRule) string {
		var parts []string
		for _, r := range rules {
			parts = append(parts, strings.Join(r.Verbs, ",")+" "+strings.Join(r.Resources, ",")+" "+strings.Join(r.ResourceNames, ","))
		}
		return strings.Join(parts, "; ")
	}
	const leases = "create leases ; get,update leases test"
	cases := map[string]struct {
		args []string
		want []string
	}{
		"every namespace": {nil, []string{"cluster: list pods ", "brasa: " + leases}},
		"chosen namespaces": {[]string{"--set", "namespaces={shop,pay}"},
			[]string{"brasa: " + leases, "shop: list pods ", "pay: list pods "}},
		"throttling": {[]string{"--set", "throttling.enabled=true"},
			[]string{"cluster: list pods ", "cluster: get nodes/metrics ", "brasa: " + leases}},
		"throttling in chosen namespaces": {[]string{"--set", "throttling.enabled=true,namespaces={shop}"},
			[]string{"cluster: get nodes/metrics ", "brasa: " + leases, "shop: list pods "}},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			objects := render(t, c.args...)
			var got []string
			for _, r := range find[*rbacv1.ClusterRole](objects) {
				got = append(got, "cluster: "+describe(r.Rules))
			}
			for _, r := range find[*rbacv1.Role](objects) {
				got = append(got, r.Namespace+": "+describe(r.Rules))
			}
			slices.Sort(got)
			slices.Sort(c.want)
			if !slices.Equal(got, c.want) {
				t.Errorf("got  %q\nwant %q", got, c.want)
			}
			bindings := len(find[*rbacv1.ClusterRoleBinding](objects)) + len(find[*rbacv1.RoleBinding](objects))
			if bindings != len(c.want) {
				t.Errorf("%d bindings for %d roles", bindings, len(c.want))
			}
		})
	}
}

func TestCollectorIsIsolatedOnTheNetwork(t *testing.T) {
	t.Parallel()
	policies := find[*networkingv1.NetworkPolicy](render(t))
	if len(policies) != 1 || len(policies[0].Spec.PolicyTypes) != 2 || len(policies[0].Spec.Ingress) != 0 {
		t.Fatalf("policies %+v", policies)
	}
	for _, rule := range policies[0].Spec.Egress {
		if len(rule.To) == 0 || len(rule.Ports) == 0 {
			t.Errorf("open egress rule %+v", rule)
		}
	}
}

// The kubelet is only reached when its metrics are wanted.
func TestThrottlingIsOffByDefault(t *testing.T) {
	t.Parallel()
	cases := map[string]struct {
		set    string
		flags  []string
		egress string
	}{
		"off":                      {"", nil, ""},
		"insecure without feature": {"throttling.insecureSkipVerify=true", nil, ""},
		"on":                       {"throttling.enabled=true", []string{"-kubelet-metrics", "-kubelet-port=10250"}, "0.0.0.0/0 10250"},
		"on, narrower": {"throttling.enabled=true,throttling.kubeletPort=10251,networkPolicy.kubelet.cidr=10.1.0.0/16",
			[]string{"-kubelet-metrics", "-kubelet-port=10251"}, "10.1.0.0/16 10251"},
		"insecure": {"throttling.enabled=true,throttling.insecureSkipVerify=true",
			[]string{"-kubelet-metrics", "-kubelet-port=10250", "-kubelet-insecure-tls"}, "0.0.0.0/0 10250"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			objects := render(t, "--set", c.set)
			var flags []string
			for _, arg := range find[*appsv1.Deployment](objects)[0].Spec.Template.Spec.Containers[0].Args {
				if strings.HasPrefix(arg, "-kubelet") {
					flags = append(flags, arg)
				}
			}
			if !slices.Equal(flags, c.flags) {
				t.Errorf("flags %q, want %q", flags, c.flags)
			}
			rules := find[*networkingv1.NetworkPolicy](objects)[0].Spec.Egress
			egress := ""
			for _, rule := range rules[2:] {
				egress += rule.To[0].IPBlock.CIDR + " " + rule.Ports[0].Port.String()
			}
			if egress != c.egress {
				t.Errorf("egress %q, want %q", egress, c.egress)
			}
		})
	}
}

// The example must select the collector by the labels the chart gives it.
func TestExamplePolicyMatchesTheCollector(t *testing.T) {
	t.Parallel()
	data, err := os.ReadFile("examples/service-networkpolicy.yaml")
	if err != nil {
		t.Fatal(err)
	}
	policy := find[*networkingv1.NetworkPolicy](decode(t, string(data)))[0]
	from := policy.Spec.Ingress[1].From[0]
	labels := find[*appsv1.Deployment](render(t))[0].Spec.Template.Labels
	for key, value := range from.PodSelector.MatchLabels {
		if labels[key] != value {
			t.Errorf("label %s is %q in the collector, not %q", key, labels[key], value)
		}
	}
	if from.NamespaceSelector == nil {
		t.Error("any namespace could reach the profiling port")
	}
}

func TestEmulatorEndpoint(t *testing.T) {
	const endpoint = "http://10.42.0.4:5000"
	pod := find[*appsv1.Deployment](render(t, "--set", "motoEndpoint="+endpoint))[0].Spec.Template.Spec
	if len(pod.Volumes) != 0 || !slices.Contains(pod.Containers[0].Args, "-moto-endpoint="+endpoint) {
		t.Fatalf("emulator storage: %+v", pod)
	}
}
