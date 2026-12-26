// livecheck 输出本地库的统计（只读，不含笔记内容）。
package main

import (
	"database/sql"
	"fmt"
	"os"
	"path/filepath"

	_ "modernc.org/sqlite"

	"vivonote/internal/setup"
)

func main() {
	p := filepath.ToSlash(filepath.Join(setup.DataDir(), "notes.db"))
	db, err := sql.Open("sqlite", "file:"+p+"?mode=ro")
	if err != nil {
		panic(err)
	}
	for _, q := range os.Args[1:] {
		rows, err := db.Query(q)
		if err != nil {
			fmt.Println(q, err)
			continue
		}
		cols, _ := rows.Columns()
		for rows.Next() {
			v := make([]any, len(cols))
			for i := range v {
				v[i] = new(any)
			}
			_ = rows.Scan(v...)
			for i := range v {
				fmt.Print(cols[i], "=", *(v[i].(*any)), " ")
			}
			fmt.Println()
		}
		fmt.Println("--")
	}
}
