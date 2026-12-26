package quiz

import (
	"database/sql"
	_ "embed"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"

	"github.com/mahmudrafi24/study-help-backend/internal/platform"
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
	if !platform.Valid(e.Subject, 100) || !platform.Valid(e.Title, 100) || e.Minutes < 1 || e.Minutes > 240 || e.Published == nil || len(e.Questions) < 1 || len(e.Questions) > 100 {
		return platform.Invalid
	}
	for i := range e.Questions {
		q := &e.Questions[i]
		q.Prompt = strings.TrimSpace(q.Prompt)
		q.Explanation = strings.TrimSpace(q.Explanation)
		if !platform.Valid(q.Prompt, 2000) || !platform.Valid(q.Explanation, 2000) || q.Correct == nil || *q.Correct < 0 || *q.Correct > 3 || len(q.Choices) != 4 {
			return platform.Invalid
		}
		seen := map[string]bool{}
		for j, s := range q.Choices {
			s = strings.TrimSpace(s)
			if !platform.Valid(s, 2000) || seen[s] {
				return platform.Error(422, "Provide four distinct, non-empty choices")
			}
			seen[s] = true
			q.Choices[j] = s
		}
	}
	return nil
}

func (e exam) summary() platform.Object {
	return platform.Object{"title": e.Title, "subject": e.Subject, "minutes": e.Minutes, "count": len(e.Questions)}
}

func (a *Service) Exams(_ *http.Request, u platform.Principal) (any, error) {
	query := "SELECT id,content,revision FROM exams ORDER BY id"
	if u.Role == "admin" {
		query += " DESC"
	}
	rows, err := a.DB.Query(query)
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

func (a *Service) WriteExam(r *http.Request, _ platform.Principal) (any, error) {
	var res sql.Result
	var err error
	if r.Method == "POST" {
		var e exam
		if platform.Decode(r, &e) != nil {
			return nil, platform.Invalid
		}
		if err = e.validate(); err != nil {
			return nil, err
		}
		raw, _ := json.Marshal(e)
		res, err = a.DB.Exec("INSERT INTO exams(content) VALUES(?)", string(raw))
		if err != nil {
			return nil, err
		}
		id, err := res.LastInsertId()
		return platform.Object{"id": id}, err
	}
	id, err := platform.Positive(r.PathValue("id"))
	if err != nil {
		return nil, err
	}
	if r.Method == "PUT" {
		var d struct {
			exam
			Revision int64
		}
		if platform.Decode(r, &d) != nil || d.Revision < 1 {
			return nil, platform.Invalid
		}
		if err = d.validate(); err != nil {
			return nil, err
		}
		raw, _ := json.Marshal(d.exam)
		res, err = a.DB.Exec("UPDATE exams SET content=?,revision=revision+1 WHERE id=? AND revision=?", string(raw), id, d.Revision)
	} else {
		rev, errRev := platform.Positive(r.URL.Query().Get("revision"))
		if errRev != nil {
			return nil, errRev
		}
		res, err = a.DB.Exec("DELETE FROM exams WHERE id=? AND revision=?", id, rev)
	}
	if err != nil {
		return nil, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return nil, platform.Error(409, "Exam changed elsewhere. Reload before continuing.")
	}
	return nil, nil
}

func (a *Service) Seed() error {
	var list []exam
	if err := json.Unmarshal(examples, &list); err != nil {
		return err
	}
	tx, err := a.DB.Begin()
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

//go:embed examples.json
var examples []byte

type Service struct {
	DB  *sql.DB
	Now func() int64
}
