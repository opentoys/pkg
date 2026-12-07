package docdb

import (
	"regexp"
	"testing"
)

func TestCompiledRegex(t *testing.T) {
	c := createTest(t, openTest(t), Field{Name: "name", Type: TypeString, Nullable: true})
	must(t, c.Insert(ctx, []Map{{Id: "a", "name": "Ada"}, {Id: "b", "name": "Bob"}, {Id: "c", "name": nil}, {Id: "d"}}))
	pattern := regexp.MustCompile("^A")
	q := c.Filter(Map{"name": OpRegexf(pattern)})
	for i := 0; i < 2; i++ {
		rows := find(t, c, Map{"name": Map{OpRegex: "^A"}})
		var got []Map
		must(t, q.Find(ctx, &got))
		if len(got) != 1 || len(rows) != 1 || got[0][Id] != rows[0][Id] {
			t.Fatal(got, rows)
		}
	}
	var nilPattern *regexp.Regexp
	var rows []Map
	reject(t, c.Filter(Map{"name": Map{OpRegex: nilPattern}}).Find(ctx, &rows))
	reject(t, c.Filter(Map{"name": Map{OpRegex: 123}}).Find(ctx, &rows))
	reject(t, c.Filter(Map{"name": Map{OpRegex: "["}}).Find(ctx, &rows))
}
