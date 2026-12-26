// Package pagekeytest reads the login page in tests.
package pagekeytest

import (
	"encoding/json"
	"net/http/httptest"
	"regexp"
)

var (
	keyRE  = regexp.MustCompile(`setItem\("graphlume\.page_key", ("[^\n]*")\); \}`)
	nextRE = regexp.MustCompile(`location\.replace\(("[^\n]*") \+ location\.hash\)`)
)

// Parse returns where a login page goes on to and the key it keeps, or two
// empty strings when rec is not a login page.
func Parse(rec *httptest.ResponseRecorder) (next, key string) {
	body := rec.Body.String()
	k, n := keyRE.FindStringSubmatch(body), nextRE.FindStringSubmatch(body)
	if k == nil || n == nil || json.Unmarshal([]byte(k[1]), &key) != nil || json.Unmarshal([]byte(n[1]), &next) != nil {
		return "", ""
	}
	return next, key
}
