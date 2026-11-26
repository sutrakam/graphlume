package db

import "testing"

// TestSQLAlchemyModelsImportedFromAnotherFileAreStagedAsReferences: the commonest
// FastAPI layout — models in models.py, a session parameter annotated
// AsyncSession, a row built and added — used to produce nothing at all.
func TestSQLAlchemyModelsImportedFromAnotherFileAreStagedAsReferences(t *testing.T) {
	src := `from sqlalchemy import select
from sqlalchemy.ext.asyncio import AsyncSession
from app.domain.models import (
    User,
    Team as T,
)


async def create(db: AsyncSession, name: str) -> User:
    row = User(name=name)
    db.add(row)
    await db.flush()
    return row


async def find(db: AsyncSession, uid: int):
    return await db.get(User, uid)


async def teams(db: AsyncSession):
    return (await db.scalars(select(T))).all()


async def other():
    async with SessionLocal() as s:
        await s.delete(await s.get(User, 1))
`
	got := map[string]map[Access]bool{}
	for _, st := range ORMStatements("app/services/people.py", []byte(src)) {
		for _, tb := range st.Tables {
			if got[tb] == nil {
				got[tb] = map[Access]bool{}
			}
			got[tb][st.Access] = true
		}
	}
	user := EntityRef("app.domain.models", "user")
	team := EntityRef("app.domain.models", "team")
	if !got[user][AccessWrite] || !got[user][AccessRead] {
		t.Errorf("User accesses %v, want a write (db.add) and a read (db.get); all: %v", got[user], got)
	}
	if !got[team][AccessRead] {
		t.Errorf("Team (imported as T) read through select(T) missing; all: %v", got)
	}
	if m, c, ok := ParseEntityRef(user); !ok || m != "app.domain.models" || c != "user" {
		t.Errorf("ParseEntityRef(%q) = %q %q %v", user, m, c, ok)
	}
}

func TestSQLAlchemySelectFromNamesTheEntity(t *testing.T) {
	src := `from sqlalchemy import func, select
from app.domain.models import DocBundleTemplate


async def count_refs(db, cid):
    stmt = (
        select(func.count())
        .select_from(DocBundleTemplate)
        .where(DocBundleTemplate.customer_id == cid)
    )
    return (await db.execute(stmt)).scalar()
`
	ref := EntityRef("app.domain.models", "docbundletemplate")
	for _, st := range ORMStatements("app/api/routes/refs.py", []byte(src)) {
		for _, tb := range st.Tables {
			if tb == ref && st.Access == AccessRead {
				return
			}
		}
	}
	t.Errorf("select_from(DocBundleTemplate) not read; got %+v", ORMStatements("app/api/routes/refs.py", []byte(src)))
}

// TestEveryConsecutiveImportIsRead: two `from ... import` lines in a row.
func TestEveryConsecutiveImportIsRead(t *testing.T) {
	src := "from sqlalchemy import select\nfrom app.models import User\nfrom app.other import Team\nfrom app.third import Org\n"
	got := pyImports(lexIndented(src))
	for _, n := range []string{"select", "User", "Team", "Org"} {
		if _, ok := got[n]; !ok {
			t.Errorf("import of %s missed: %v", n, got)
		}
	}
}

// TestAVariableReusedAcrossFunctionsTakesItsNearestBinding: `row` is a
// different model in each function; db.add(row) writes the one bound just
// above it.
func TestAVariableReusedAcrossFunctionsTakesItsNearestBinding(t *testing.T) {
	src := `from sqlalchemy.ext.asyncio import AsyncSession
from app.models import User, Request


async def make_user(db: AsyncSession):
    row = User(name="a")
    db.add(row)


async def make_request(db: AsyncSession):
    row = Request(kind="b")
    db.add(row)
`
	byLine := map[int]string{}
	for _, st := range ORMStatements("app/services/x.py", []byte(src)) {
		for _, tb := range st.Tables {
			byLine[st.Line] = tb
		}
	}
	if byLine[7] != EntityRef("app.models", "user") || byLine[12] != EntityRef("app.models", "request") {
		t.Errorf("writes %v", byLine)
	}
}
