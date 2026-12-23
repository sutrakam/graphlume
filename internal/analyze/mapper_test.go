package analyze

import (
	"fmt"
	"strings"
	"testing"
)

const userMapperXML = `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE mapper PUBLIC "-//mybatis.org//DTD Mapper 3.0//EN" "http://mybatis.org/dtd/mybatis-3-mapper.dtd">
<mapper namespace="com.example.UserMapper">
  <select id="findById" resultType="User">
    SELECT id, name FROM users WHERE id = #{id}
  </select>
  <select id="search" resultType="User">
    SELECT * FROM users
    <where>
      <if test="name != null">name = #{name}</if>
    </where>
  </select>
  <insert id="insert">
    INSERT INTO users (id, name) VALUES (#{id}, #{name})
  </insert>
  <delete id="purge">
    DELETE FROM ${table}
  </delete>
</mapper>
`

func locatedSummary(path, src string) []string {
	var out []string
	for _, s := range statementsIn(path, []byte(src)) {
		out = append(out, fmt.Sprintf("%d %s %s %s %v %s", s.Line, s.Verb, s.Access, strings.Join(s.Tables, ","), s.Certain, s.Framework))
	}
	return out
}

// The purge statement deletes from `${table}`: the substitution becomes `?`,
// which names no table, and Parse declines the statement rather than invent one.
func TestMyBatisMapperStatements(t *testing.T) {
	got := locatedSummary("src/main/resources/mapper/UserMapper.xml", userMapperXML)
	want := []string{
		"4 SELECT READ users true mybatis",
		"7 SELECT READ users false mybatis",
		"13 INSERT WRITE users true mybatis",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("got:\n  %s\nwant:\n  %s", strings.Join(got, "\n  "), strings.Join(want, "\n  "))
	}
	// The same document under a name that is not a mapper's is not read: an
	// XML file is only a mapper by its name and its <mapper> root together.
	if got := statementsIn("src/main/resources/logback.xml", []byte(userMapperXML)); len(got) != 0 {
		t.Errorf("a non-mapper XML path yielded %+v", got)
	}
	if !Wants("src/main/resources/mapper/UserMapper.xml") {
		t.Error("a mapper XML has no grammar; Wants must say yes or the pipeline never reads it")
	}
	if Wants("src/main/resources/logback.xml") {
		t.Error("logback.xml is not a mapper")
	}
}
