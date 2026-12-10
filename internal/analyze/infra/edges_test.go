package infra

import (
	"encoding/json"
	"strings"
	"testing"
)

const chainK8s = `apiVersion: apps/v1
kind: Deployment
metadata:
  name: orders-api
  namespace: prod
spec:
  template:
    metadata:
      labels:
        app: orders
    spec:
      containers:
        - name: app
          image: ghcr.io/acme/orders:1.4.0
          env:
            - name: LOG_LEVEL
              value: sentinel-literal-value
            - name: DB_PASSWORD
              valueFrom:
                secretKeyRef: {name: db-creds, key: password}
          envFrom:
            - configMapRef: {name: orders-config}
---
apiVersion: v1
kind: Service
metadata:
  name: orders-api
  namespace: prod
spec:
  selector:
    app: orders
  ports:
    - port: 80
      targetPort: 8080
---
apiVersion: v1
kind: Secret
metadata:
  name: db-creds
  namespace: prod
data:
  password: c2VudGluZWwtc2VjcmV0
---
apiVersion: v1
kind: ConfigMap
metadata:
  name: orders-config
  namespace: prod
data:
  mode: x
`

const chainCompose = `services:
  orders:
    image: ghcr.io/acme/orders:1.4.0
    build:
      context: ./services/orders
`

const chainDockerfile = "FROM golang:1.25 AS build\nRUN go build -o /app .\nFROM alpine\nENTRYPOINT [\"/app\", \"serve\"]\n"

func parseAll(t *testing.T, srcs map[string]string) []File {
	t.Helper()
	var out []File
	for _, p := range sortedKeys(srcs) {
		f, ok := Parse(p, []byte(srcs[p]))
		if !ok {
			t.Fatalf("%s not recognised", p)
		}
		out = append(out, f)
	}
	return out
}

func sortedKeys(m map[string]string) []string {
	var ks []string
	for k := range m {
		ks = append(ks, k)
	}
	for i := range ks {
		for j := i + 1; j < len(ks); j++ {
			if ks[j] < ks[i] {
				ks[i], ks[j] = ks[j], ks[i]
			}
		}
	}
	return ks
}

func findLink(ls []Link, rel Rel, fromName, toName string) (Link, bool) {
	for _, l := range ls {
		if l.Rel == rel && strings.HasSuffix(l.From.Name, fromName) && strings.HasSuffix(l.To.Name, toName) {
			return l, true
		}
	}
	return Link{}, false
}

func TestK8sServiceToDockerfileChain(t *testing.T) {
	files := parseAll(t, map[string]string{
		"k8s/orders.yaml":            chainK8s,
		"compose.yaml":               chainCompose,
		"services/orders/Dockerfile": chainDockerfile,
		".github/workflows/release.yml": `name: release
on:
  push:
    branches: [main]
jobs:
  build:
    runs-on: ubuntu-latest
    steps:
      - run: docker build -t ghcr.io/acme/orders:${{ github.sha }} -f services/orders/Dockerfile .
  deploy:
    needs: build
    runs-on: ubuntu-latest
    steps:
      - run: kubectl apply -f k8s/
  infra:
    needs: [build]
    steps:
      - run: terraform apply -auto-approve
        working-directory: infra
`,
		"infra/main.tf": "resource \"aws_db_instance\" \"main\" {\n  password = \"sentinel-tf-secret\"\n}\n",
	})
	ls := Links(files)

	// Service -> workload container.
	if _, ok := findLink(ls, RelDeploys, "prod/orders-api", "prod/orders-api/app"); !ok {
		t.Errorf("Service does not deploy to its workload container: %+v", ls)
	}
	// container -> image.
	l, ok := findLink(ls, RelDeploys, "prod/orders-api/app", "ghcr.io/acme/orders")
	if !ok || l.To.Kind != NodeImage {
		t.Errorf("container does not deploy its image: %+v", ls)
	}
	// Dockerfile (final stage) builds that image, through compose.
	b, ok := findLink(ls, RelBuilds, "stage2", "ghcr.io/acme/orders")
	if !ok || b.From.Path != "services/orders/Dockerfile" {
		t.Errorf("Dockerfile does not build the image: %+v", ls)
	}
	// Dockerfile -> entry point.
	if e, ok := findLink(ls, RelConfigures, "stage2", "/app"); !ok || e.To.Kind != NodeEntrypoint {
		t.Errorf("stage has no entry point edge: %+v", ls)
	}
	// CI: build job builds from the same Dockerfile; deploy job deploys manifests;
	// terraform job provisions; needs triggers.
	if _, ok := findLink(ls, RelBuilds, "stage2", "ghcr.io/acme/orders"); !ok {
		t.Errorf("no builds edge")
	}
	if _, ok := findLink(ls, RelDeploys, "release/deploy", "prod/orders-api/app"); !ok {
		t.Errorf("kubectl apply job does not deploy the workload: %+v", ls)
	}
	if _, ok := findLink(ls, RelProvisions, "release/infra", "main"); !ok {
		t.Errorf("terraform job does not provision: %+v", ls)
	}
	if _, ok := findLink(ls, RelTriggers, "release/build", "release/deploy"); !ok {
		t.Errorf("needs is not a triggers edge: %+v", ls)
	}
	if _, ok := findLink(ls, RelTriggers, "push", "release/build"); !ok {
		t.Errorf("event does not trigger the root job: %+v", ls)
	}
}

func TestEnvEdgeHasNoValue(t *testing.T) {
	files := parseAll(t, map[string]string{"k8s/orders.yaml": chainK8s})
	ls := Links(files)

	if _, ok := findLink(ls, RelConfigures, "db-creds", "prod/orders-api/app"); !ok {
		t.Fatalf("Secret does not configure the container that references it: %+v", ls)
	}
	if _, ok := findLink(ls, RelConfigures, "orders-config", "prod/orders-api/app"); !ok {
		t.Errorf("envFrom ConfigMap does not configure the container: %+v", ls)
	}
	raw, _ := json.Marshal(ls)
	for _, s := range []string{"sentinel-literal-value", "c2VudGluZWwtc2VjcmV0", "sentinel-secret"} {
		if strings.Contains(string(raw), s) {
			t.Errorf("a value reached an edge: %s", raw)
		}
	}
	tf := parseAll(t, map[string]string{"infra/main.tf": "resource \"aws_db_instance\" \"main\" {\n  password = \"sentinel-tf-secret\"\n}\n"})
	raw, _ = json.Marshal(Links(tf))
	if strings.Contains(string(raw), "sentinel-tf-secret") {
		t.Errorf("terraform value leaked: %s", raw)
	}
}
