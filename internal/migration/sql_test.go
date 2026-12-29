package migration

import (
	"errors"
	"github.com/go-sql-driver/mysql"
	"strings"
	"testing"
)

func TestPlan(t *testing.T) {
	script := "-- header;\nCREATE TABLE IF NOT EXISTS t (id INT, msg VARCHAR(30) DEFAULT 'a;b');\n/* ; */ ALTER TABLE t ADD COLUMN c decimal(10,2);\nALTER TABLE t ADD INDEX idx (id, c); INSERT INTO t VALUES (1,'ok;#',42);"
	plan, err := Parse(script)
	if err != nil || len(plan) != 4 || plan[0].line != 2 || !strings.Contains(plan[0].text, "'a;b'") {
		t.Fatalf("wrong SQL plan: %+v %v", plan, err)
	}
	for i, code := range []uint16{0, 1060, 1061, 0} {
		for _, actual := range []uint16{1060, 1061, 1062, 1142} {
			if plan[i].duplicate(&mysql.MySQLError{Number: actual}) != (actual == code) {
				t.Errorf("%d / %d", i, actual)
			}
		}
	}
	if plan[1].duplicate(errors.New("1060")) {
		t.Fatal("ignored arbitrary error")
	}
	for _, s := range []string{"DROP TABLE t", "USE other", "CREATE TABLE t (id int)", "ALTER TABLE t ADD a INT, ADD b INT", "ALTER TABLE t ADD COLUMN (a int,b int)", "ALTER TABLE t DROP a", "UPDATE db.t SET a=1", "UPDATE t SET a='private-data", "/*!50000 USE x */", "DELIMITER //"} {
		v, err := Parse(script + s)
		if err == nil || len(v) != 0 || strings.Contains(err.Error(), "private-data") {
			t.Errorf("unsafe partial execution for %q", s)
		}
	}
}
