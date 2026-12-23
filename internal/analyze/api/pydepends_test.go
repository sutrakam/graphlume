package api

import (
	"fmt"
	"strings"
	"testing"
)

func TestPythonDependsReadsEveryPlaceADependencyIsWritten(t *testing.T) {
	src := `from typing import Annotated
import fastapi
from fastapi import APIRouter, Depends, FastAPI, Security
from other_lib import Provide

from .deps import auth, get_db, limiter, scheme

oauth2 = Scheme(url="/token")  # an instance
DB = Annotated[Session, Depends(get_db)]

app = FastAPI(dependencies=[Depends(auth)])
router = APIRouter(
    prefix="/items",
    dependencies=[
        Depends(limiter),  # one per line
    ],
)
app.include_router(router, dependencies=[fastapi.Depends(auth)])


class Bearer(Base, Generic[T], metaclass=Meta):
    pass


@router.get("/x", dependencies=[Depends(auth)])
async def read(
    db: DB,
    token: str = Depends(oauth2),
    user=Security(scheme, scopes=["me"]),
    common: Annotated[Params, Depends()] = None,
    other=Provide(thing),
    text: str = "Depends(not_code)",
):
    """Depends(in_a_docstring)"""
    return Depends(in_the_body)
`
	d := PythonDepends([]byte(src))
	var got []string
	for _, dep := range d.Deps {
		got = append(got, fmt.Sprintf("%d %s place=%d owner=%s@%d", dep.Line, dep.Name, dep.Place, dep.Owner, dep.OwnerLine))
	}
	want := []string{
		"9 get_db place=4 owner=DB@9",
		"11 auth place=2 owner=app@11",
		"15 limiter place=2 owner=router@12",
		"18 auth place=3 owner=@18",
		"25 auth place=1 owner=@25",
		"28 oauth2 place=0 owner=read@26",
		"29 scheme place=0 owner=read@26",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("dependencies:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	if d.Instances["oauth2"] != "Scheme" {
		t.Errorf("instances: %v", d.Instances)
	}
	if strings.Join(d.Bases["Bearer"], ",") != "Base,Generic" {
		t.Errorf("bases: %v", d.Bases)
	}
	typed := false
	for _, a := range d.Annotations {
		if a.Name == "DB" && a.Func == "read" && a.FuncLine == 26 && a.Line == 27 {
			typed = true
		}
	}
	if !typed {
		t.Errorf("the parameter typed DB is not among the annotations: %+v", d.Annotations)
	}
}

// A function called Depends that is not FastAPI's asks for something else.
func TestPythonDependsIgnoresADependsThatIsNotFastAPIs(t *testing.T) {
	d := PythonDepends([]byte("from taskiq import Depends\n\ndef job(db=Depends(get_db)):\n    pass\n"))
	if len(d.Deps) != 0 {
		t.Errorf("dependencies: %+v", d.Deps)
	}
}
