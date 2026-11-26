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
