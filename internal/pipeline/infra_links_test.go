package pipeline

import (
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/analyze/infra"
	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

func TestInfraEdgesServiceDeploysWorkload(t *testing.T) {
	src := `apiVersion: apps/v1
kind: Deployment
metadata: {name: api}
spec:
  template:
    metadata:
      labels: {app: api}
    spec:
      containers:
        - name: app
          image: example/api:1
---
apiVersion: v1
kind: Service
metadata: {name: api}
spec:
  selector: {app: api}
  ports: [{port: 80, targetPort: 8080}]
`
	f, ok := infra.Parse("k8s/api.yaml", []byte(src))
	if !ok {
		t.Fatal("not parsed")
	}
	ids := map[string]int64{}
	for i, s := range infraSymbols(f) {
		ids[s.FQN] = int64(i + 1)
	}
	var got bool
	for _, e := range infraEdges(f, func(fqn string) int64 { return ids[fqn] }) {
		if e.Kind == model.EdgeDeploys &&
			e.SrcID == ids[infra.UnitFQN("k8s/api.yaml", "api")] &&
			e.DstID == ids[infra.UnitFQN("k8s/api.yaml", "api/app")] {
			got = true
		}
	}
	if !got {
		t.Fatal("no DEPLOYS edge from the Service to its workload container")
	}
}
