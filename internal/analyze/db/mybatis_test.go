package db

import "testing"

func TestMyBatisMapperSQL(t *testing.T) {
	got := MyBatisMapperSQL(string(fixture(t, "UserMapper.xml")))
	want := []MapperSQL{
		{Text: "SELECT id, name FROM users WHERE id = ?", Line: 5},
		{Text: "SELECT * FROM users name = ?", Line: 8, Dynamic: true},
		{Text: "INSERT INTO users (id, name) VALUES (?, ?)", Line: 14},
		{Text: "UPDATE users SET name = ? WHERE id > 0", Line: 17},
		{Text: "DELETE FROM ?", Line: 20, Dynamic: true},
	}
	if len(got) != len(want) {
		t.Fatalf("got %d statements %+v, want %d", len(got), got, len(want))
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("[%d] got %+v, want %+v", i, got[i], want[i])
		}
	}
	if got := MyBatisMapperSQL(string(fixture(t, "UserMapper_plain.xml"))); got != nil {
		t.Errorf("a document whose root is not <mapper> yielded %+v", got)
	}
}

func TestIsMyBatisMapperPath(t *testing.T) {
	for path, want := range map[string]bool{
		"src/main/resources/com/example/UserMapper.xml": true,
		"src/main/resources/mapper/user.xml":            true,
		"mappers/order.xml":                             true,
		"src/main/resources/OrderDao.xml":               true,
		"pom.xml":                                       false,
		"src/main/resources/logback.xml":                false,
		"src/main/java/UserMapper.java":                 false,
	} {
		if got := IsMyBatisMapperPath(path); got != want {
			t.Errorf("IsMyBatisMapperPath(%q) = %v, want %v", path, got, want)
		}
	}
}
