package collect

import (
	_ "k8s.io/client-go/kubernetes"                        // keeps the dependencies of issue 13 in go.mod
	_ "k8s.io/client-go/kubernetes/fake"                   // same
	_ "k8s.io/client-go/tools/leaderelection"              // same
	_ "k8s.io/client-go/tools/leaderelection/resourcelock" // same
)
