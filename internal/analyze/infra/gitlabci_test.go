package infra

import (
	"encoding/json"
	"strings"
	"testing"
)

const gitlabSrc = `stages:
  - build
  - test
  - deploy

include:
  - local: ci/lint.yml
  - template: Security/SAST.gitlab-ci.yml

variables:
  DEPLOY_TOKEN: glpat-aaaaaaaaaaaaaaaaaaaa

.docker: &docker
  image: docker:24

build-image:
  <<: *docker
  stage: build
  script:
    - docker build -t registry.example.com/shop/api:$CI_COMMIT_SHA -f services/api/Dockerfile services/api

unit-tests:
  stage: test
  script: go test ./...

deploy:
  stage: deploy
  needs: [build-image]
  script:
    - kubectl apply -f k8s/
    - terraform -chdir=infra apply -auto-approve
`

func TestGitLabCI(t *testing.T) {
	if classify(".gitlab-ci.yml") != classGitLabCI || classify("ci/.gitlab/ci/deploy.yml") != classGitLabCI {
		t.Fatal("GitLab CI files not classified")
	}
	f, ok := Parse(".gitlab-ci.yml", []byte(gitlabSrc))
	if !ok || f.Format != FormatGitLabCI {
		t.Fatalf("ok=%v format %q", ok, f.Format)
	}
	got := map[string]string{}
	for _, u := range f.Units {
		var ops []string
		for _, op := range u.Ops {
			ops = append(ops, op.Verb+":"+op.Path+op.File+"@"+op.Image)
		}
		got[u.Name] = u.Type + " [" + strings.Join(u.DependsOn, ",") + "] " + strings.Join(ops, " ")
	}
	want := map[string]string{
		"gitlab-ci":                   "workflow [] ",
		"ci/lint.yml":                 "include [] ",
		"Security/SAST.gitlab-ci.yml": "include [] ",
		"gitlab-ci/build-image":       "job [] docker-build:services/api/Dockerfile@registry.example.com/shop/api",
		"gitlab-ci/unit-tests":        "job [build-image] ",
		"gitlab-ci/deploy":            "job [build-image] kubectl-apply:k8s@ terraform-apply:infra@",
	}
	if len(got) != len(want) {
		t.Fatalf("units:\n%v\nwant:\n%v", got, want)
	}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("%s: got %q, want %q", k, got[k], v)
		}
	}
	blob, _ := json.Marshal(f)
	if strings.Contains(string(blob), "glpat-") {
		t.Errorf("a variable value reached the result: %s", blob)
	}

	// The same jobs are linked the way a GitHub workflow's are.
	var triggers []string
	for _, l := range Links([]File{f}) {
		if l.Rel == RelTriggers {
			triggers = append(triggers, l.From.Name+">"+l.To.Name)
		}
	}
	if strings.Join(triggers, " ") != "gitlab-ci/build-image>gitlab-ci/deploy gitlab-ci/build-image>gitlab-ci/unit-tests" {
		t.Errorf("trigger links: %v", triggers)
	}

	// The same text in a file GitLab does not read is not a pipeline.
	if _, ok := Parse("docs/example-ci.yml", []byte(gitlabSrc)); ok {
		t.Error("a YAML file outside GitLab's paths was read as a pipeline")
	}
}
