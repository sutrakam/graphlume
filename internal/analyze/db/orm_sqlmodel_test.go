package db

import "testing"

func TestORMSQLModelDeclaresTables(t *testing.T) {
	src := `from sqlmodel import Field, SQLModel


class UserBase(SQLModel):
    email: str


class User(UserBase, table=True):
    id: int = Field(primary_key=True)


class Item(
    ItemBase,
    table=True,
):
    __tablename__ = "items"


class UserPublic(UserBase):
    id: int


class Flag(SQLModel, table=False):
    id: int
`
	checkSummary(t, "app/models.py", src, []string{
		"8 sqlmodel.model DDL user",
		"12 sqlmodel.model DDL items certain",
	})
	checkSummary(t, "x.py", "class User(Base, table=True):\n    pass\n", nil)
}
