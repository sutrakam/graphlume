package pipeline

import "testing"

// app.mount("/subapi", subapi) serves the sub-application's routes below the
// path, whether the sub-application is declared in the same file or imported.
func TestFastAPISubApplicationMount(t *testing.T) {
	got := goSignatures(t, map[string]string{
		"main.py": `from fastapi import FastAPI
from fastapi.staticfiles import StaticFiles
from api import v1

app = FastAPI()
subapi = FastAPI()


@subapi.get("/sub")
def read_sub():
    return {}


app.mount("/subapi", subapi)
app.mount("/v1", v1.app)
app.mount("/static", StaticFiles(directory="static"), name="static")
`,
		"api/__init__.py": "",
		"api/v1.py": `from fastapi import FastAPI

app = FastAPI()


@app.get("/items")
def items():
    return []
`,
	})
	hasAll(t, got, "GET /subapi/sub", "GET /v1/items")
	for _, g := range got {
		if g == "GET /subapi/subapi/sub" || g == "GET /sub" || g == "GET /items" {
			t.Errorf("wrong mount: %v", got)
		}
	}
}
