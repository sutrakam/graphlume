package db

import "testing"

// TestGORMDestinationIsAWholeArgument: the table of `Find(&a)` is a's type.
// A field of the same variable passed as a condition (`Where(a.ID)`) and a
// function DECLARED with a gorm parameter (`func AutoMigrate(db *gorm.DB)`)
// name no table, and neither does a gorm handle passed to an application
// function of that name: they were read as tables `ids` and `dbs`.
func TestGORMDestinationIsAWholeArgument(t *testing.T) {
	src := `package store

import "github.com/jinzhu/gorm"

type Article struct {
	ID uint
}

type ArticleStore struct {
	db *gorm.DB
}

func AutoMigrate(db *gorm.DB) {
	db.AutoMigrate(&Article{})
}

func (as *ArticleStore) Reload(a *Article) error {
	return as.db.Where(a.ID).Preload("Tags").Find(&a).Error
}

func (as *ArticleStore) One(c *Article) error {
	return as.db.Where(c.ID).First(c).Error
}

var d *gorm.DB

func setup() {
	db.AutoMigrate(d)
}
`
	got := map[string]bool{}
	for _, st := range ORMStatements("store/article.go", []byte(src)) {
		for _, tb := range namedTables(st.Tables) {
			got[st.Verb+" "+tb] = true
		}
	}
	for _, want := range []string{"gorm.AutoMigrate articles", "gorm.Find articles", "gorm.First articles"} {
		if !got[want] {
			t.Errorf("missing %q in %v", want, got)
		}
	}
	for k := range got {
		if k == "gorm.Find ids" || k == "gorm.First ids" || k == "gorm.AutoMigrate dbs" {
			t.Errorf("invented %q", k)
		}
	}
	if len(got) != 3 {
		t.Errorf("got %v, want exactly the three accesses of articles", got)
	}
}
