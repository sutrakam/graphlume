package githubapp

import "strings"

// maxAnnotations is how many annotations one check-run request may carry.
const maxAnnotations = 50

// Annotation is one line-level note on a check run.
type Annotation struct {
	Path    string `json:"path"`
	Line    int    `json:"start_line"`
	EndLine int    `json:"end_line"`
	Level   string `json:"annotation_level"` // notice, warning or failure
	Title   string `json:"title,omitempty"`
	Message string `json:"message"`
}

// Verdict is the pull request's verdict: BLOCK, REVIEW or APPROVE, with the
// reasons for it.
type Verdict struct {
	Verdict string
	Reasons []string
}

// CheckRun is the body of a create-check-run request.
type CheckRun struct {
	Name       string         `json:"name"`
	HeadSHA    string         `json:"head_sha"`
	Status     string         `json:"status"`
	Conclusion string         `json:"conclusion"`
	Output     CheckRunOutput `json:"output"`
}

// CheckRunOutput is a check run's title, summary and annotations.
type CheckRunOutput struct {
	Title       string       `json:"title"`
	Summary     string       `json:"summary"`
	Annotations []Annotation `json:"annotations,omitempty"`
}

// CheckRunFromVerdict builds the completed check run for a pull request's
// verdict. BLOCK fails the check; REVIEW is neutral (a person should look,
// nothing is broken); APPROVE succeeds. Anything else is neutral, so an
// unknown verdict never reads as a pass. Annotations beyond GitHub's per-
// request limit are dropped and the summary says how many.
func CheckRunFromVerdict(name, headSHA string, v Verdict, annotations []Annotation, details string) CheckRun {
	conclusion := "neutral"
	switch strings.ToUpper(v.Verdict) {
	case "BLOCK":
		conclusion = "failure"
	case "APPROVE":
		conclusion = "success"
	}
	var b strings.Builder
	b.WriteString("Verdict: " + v.Verdict + "\n")
	for _, r := range v.Reasons {
		b.WriteString("\n- " + r)
	}
	if len(annotations) > maxAnnotations {
		b.WriteString("\n\n" + itoa(len(annotations)-maxAnnotations) + " more finding(s) are not annotated.")
		annotations = annotations[:maxAnnotations]
	}
	if details != "" {
		b.WriteString("\n\n" + details)
	}
	for i := range annotations {
		if annotations[i].Line < 1 {
			annotations[i].Line = 1
		}
		if annotations[i].EndLine < annotations[i].Line {
			annotations[i].EndLine = annotations[i].Line
		}
		if annotations[i].Level == "" {
			annotations[i].Level = "warning"
		}
	}
	return CheckRun{
		Name: name, HeadSHA: headSHA, Status: "completed", Conclusion: conclusion,
		Output: CheckRunOutput{Title: "GraphLume: " + v.Verdict, Summary: b.String(), Annotations: annotations},
	}
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var d []byte
	for ; n > 0; n /= 10 {
		d = append([]byte{byte('0' + n%10)}, d...)
	}
	return string(d)
}
