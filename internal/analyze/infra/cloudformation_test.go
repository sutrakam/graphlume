package infra

import (
	"encoding/json"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

func TestApplicationTagsAreKept(t *testing.T) {
	var doc yaml.Node
	if err := yaml.Unmarshal([]byte("a: !Ref Bucket\nb: !GetAtt [Role, Arn]\nc: plain\nd: !!str x\n"), &doc); err != nil {
		t.Fatal(err)
	}
	w := newWalk()
	root := doc.Content[0]
	if got := tag(w.field(root, "a")); got != "!Ref" || text(w.field(root, "a")) != "Bucket" {
		t.Errorf("a: tag %q text %q", got, text(w.field(root, "a")))
	}
	if b := w.field(root, "b"); tag(b) != "!GetAtt" || b.Kind != yaml.SequenceNode {
		t.Errorf("b: tag %q kind %v", tag(b), b.Kind)
	}
	for _, k := range []string{"c", "d"} {
		if got := tag(w.field(root, k)); got != "" {
			t.Errorf("%s: YAML's own tag %q reported as an application tag", k, got)
		}
	}
}

const cfnSrc = `AWSTemplateFormatVersion: "2010-09-09"
Description: Orders service
Parameters:
  DBPassword:
    Type: String
    NoEcho: true
    Default: hunter2-super-secret
  Stage:
    Type: String
Resources:
  OrdersBucket:
    Type: AWS::S3::Bucket
    Properties:
      BucketName: !Sub "orders-${Stage}-${AWS::AccountId}"
  OrdersQueue:
    Type: AWS::SQS::Queue
  OrdersRole:
    Type: AWS::IAM::Role
    Properties:
      Policies:
        - PolicyDocument:
            Statement:
              - Resource: !GetAtt OrdersBucket.Arn
              - Resource:
                  Fn::GetAtt: [OrdersQueue, Arn]
  OrdersFunction:
    Type: AWS::Lambda::Function
    DependsOn: OrdersQueue
    Properties:
      Role: !GetAtt [OrdersRole, Arn]
      Environment:
        Variables:
          BUCKET: !Ref OrdersBucket
          QUEUE_URL: { "Ref": "OrdersQueue" }
          DB_PASSWORD: !Ref DBPassword
          TABLE: !Sub
            - "${Name}-orders"
            - Name: !Ref Stage
Outputs:
  BucketArn:
    Value: !GetAtt OrdersBucket.Arn
`

func TestCloudFormation(t *testing.T) {
	f, ok := Parse("deploy/template.yaml", []byte(cfnSrc))
	if !ok {
		t.Fatal("template not recognised")
	}
	if f.Format != FormatCloudFormation || len(f.Problems) != 0 {
		t.Fatalf("format %q, problems %+v", f.Format, f.Problems)
	}
	got := map[string]string{}
	for _, u := range f.Units {
		got[u.Name] = u.Type + " " + strings.Join(u.DependsOn, ",")
	}
	want := map[string]string{
		"OrdersBucket":   "resource:AWS::S3::Bucket ",
		"OrdersQueue":    "resource:AWS::SQS::Queue ",
		"OrdersRole":     "resource:AWS::IAM::Role OrdersBucket,OrdersQueue",
		"OrdersFunction": "resource:AWS::Lambda::Function OrdersQueue,OrdersRole,OrdersBucket",
	}
	if len(got) != len(want) {
		t.Fatalf("units %v, want %v", got, want)
	}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("%s: got %q, want %q", k, got[k], v)
		}
	}
	if f.Units[0].Line != 11 {
		t.Errorf("OrdersBucket cited at line %d, want 11 (its key)", f.Units[0].Line)
	}
	if len(f.KeySets) != 1 || len(f.KeySets[0].Keys) != 2 {
		t.Fatalf("parameters: %+v", f.KeySets)
	}
	if k, _ := findKey(f.KeySets[0].Keys, "DBPassword"); !k.Secret {
		t.Error("a parameter whose name says password is sensitive")
	}
	blob, _ := json.Marshal(f)
	for _, v := range []string{"hunter2-super-secret", "orders-", "AccountId", "BucketArn"} {
		if strings.Contains(string(blob), v) {
			t.Errorf("a value or an output reached the result: %q in %s", v, blob)
		}
	}
}

func TestCloudFormationJSONAndNegatives(t *testing.T) {
	src := `{"AWSTemplateFormatVersion": "2010-09-09",
 "Resources": {"Topic": {"Type": "AWS::SNS::Topic"},
  "Sub": {"Type": "AWS::SNS::Subscription", "Properties": {"TopicArn": {"Ref": "Topic"}}}}}
`
	f, ok := Parse("cfn/app.template.json", []byte(src))
	if !ok || f.Format != FormatCloudFormation || len(f.Units) != 2 || strings.Join(f.Units[1].DependsOn, ",") != "Topic" {
		t.Fatalf("JSON template: ok=%v %+v", ok, f)
	}
	// The same keys with no AWS type and no format version: an ordinary YAML
	// file that happens to say Resources.
	plain := "Resources:\n  OrdersBucket:\n    Type: bucket\n    Properties:\n      Name: !Ref Stage\n"
	if f, ok := Parse("config/resources.yaml", []byte(plain)); ok {
		t.Errorf("plain YAML read as a template: %+v", f)
	}
	if _, ok := Parse("package.json", []byte(src)); ok {
		t.Error("an arbitrary .json is not a template candidate")
	}
	if f, ok := Parse("deploy/template.yaml", []byte("AWSTemplateFormatVersion: \"2010-09-09\"\nResources: [\n")); !ok || len(f.Problems) == 0 {
		t.Errorf("a broken template must be reported, not dropped: ok=%v %+v", ok, f)
	}
}
