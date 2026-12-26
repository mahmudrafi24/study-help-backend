package main

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
)

type question struct {
	Prompt      string   `json:"prompt"`
	Choices     []string `json:"choices"`
	Correct     *int     `json:"correct"`
	Explanation string   `json:"explanation"`
}
type exam struct {
	Subject   string     `json:"subject"`
	Title     string     `json:"title"`
	Minutes   int        `json:"minutes"`
	Published *bool      `json:"published"`
	Questions []question `json:"questions"`
}

func (e *exam) validate() error {
	e.Subject = strings.TrimSpace(e.Subject)
	e.Title = strings.TrimSpace(e.Title)
	if !valid(e.Subject, 100) || !valid(e.Title, 100) || e.Minutes < 1 || e.Minutes > 240 || e.Published == nil || len(e.Questions) < 1 || len(e.Questions) > 100 {
		return invalid
	}
	for i := range e.Questions {
		q := &e.Questions[i]
		q.Prompt = strings.TrimSpace(q.Prompt)
		q.Explanation = strings.TrimSpace(q.Explanation)
		if !valid(q.Prompt, 2000) || !valid(q.Explanation, 2000) || q.Correct == nil || *q.Correct < 0 || *q.Correct > 3 || len(q.Choices) != 4 {
			return invalid
		}
		seen := map[string]bool{}
		for j, s := range q.Choices {
			s = strings.TrimSpace(s)
			if !valid(s, 2000) || seen[s] {
				return problem{422, "Provide four distinct, non-empty choices"}
			}
			seen[s] = true
			q.Choices[j] = s
		}
	}
	return nil
}

func (e exam) summary() object {
	return object{"title": e.Title, "subject": e.Subject, "minutes": e.Minutes, "count": len(e.Questions)}
}

func (a *app) exams(_ *http.Request, u user) (any, error) {
	query := "SELECT id,content,revision FROM exams ORDER BY id"
	if u.Role == "admin" {
		query += " DESC"
	}
	rows, err := a.db.Query(query)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	list := []any{}
	for rows.Next() {
		var id, rev int64
		var content []byte
		var e exam
		if err = rows.Scan(&id, &content, &rev); err != nil {
			return nil, err
		}
		if err = json.Unmarshal(content, &e); err != nil {
			return nil, err
		}
		if u.Role == "admin" {
			list = append(list, struct {
				exam
				ID       int64 `json:"id"`
				Revision int64 `json:"revision"`
			}{e, id, rev})
		} else if *e.Published {
			s := e.summary()
			s["id"] = id
			list = append(list, s)
		}
	}
	return list, rows.Err()
}

func (a *app) writeExam(r *http.Request, _ user) (any, error) {
	var res sql.Result
	var err error
	if r.Method == "POST" {
		var e exam
		if decode(r, &e) != nil {
			return nil, invalid
		}
		if err = e.validate(); err != nil {
			return nil, err
		}
		raw, _ := json.Marshal(e)
		res, err = a.db.Exec("INSERT INTO exams(content) VALUES(?)", string(raw))
		if err != nil {
			return nil, err
		}
		id, err := res.LastInsertId()
		return object{"id": id}, err
	}
	id, err := positive(r.PathValue("id"))
	if err != nil {
		return nil, err
	}
	if r.Method == "PUT" {
		var d struct {
			exam
			Revision int64
		}
		if decode(r, &d) != nil || d.Revision < 1 {
			return nil, invalid
		}
		if err = d.validate(); err != nil {
			return nil, err
		}
		raw, _ := json.Marshal(d.exam)
		res, err = a.db.Exec("UPDATE exams SET content=?,revision=revision+1 WHERE id=? AND revision=?", string(raw), id, d.Revision)
	} else {
		rev, errRev := positive(r.URL.Query().Get("revision"))
		if errRev != nil {
			return nil, errRev
		}
		res, err = a.db.Exec("DELETE FROM exams WHERE id=? AND revision=?", id, rev)
	}
	if err != nil {
		return nil, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return nil, problem{409, "Exam changed elsewhere. Reload before continuing."}
	}
	return nil, nil
}

func (a *app) seed() error {
	var list []exam
	if err := json.Unmarshal(examples, &list); err != nil {
		return err
	}
	tx, err := a.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var exists bool
	if err = tx.QueryRow("SELECT EXISTS(SELECT 1 FROM exams)").Scan(&exists); err != nil {
		return err
	}
	if exists {
		fmt.Println("Seed skipped. Exam bank already contains data.")
		return nil
	}
	for _, e := range list {
		if err = e.validate(); err != nil {
			return err
		}
		raw, _ := json.Marshal(e)
		if _, err = tx.Exec("INSERT INTO exams(content) VALUES(?)", string(raw)); err != nil {
			return err
		}
	}
	if err = tx.Commit(); err == nil {
		fmt.Printf("Added %d practice exams.\n", len(list))
	}
	return err
}
