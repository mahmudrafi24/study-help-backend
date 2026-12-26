package quiz

import (
	"database/sql"
	"encoding/json"
	"net/http"

	"github.com/mahmudrafi24/study-help-backend/internal/platform"
)

type attempt struct {
	id, examID, started, deadline int64
	finished, correct             *int64
	exam                          exam
	answers                       []*int
	name, email                   string
}

const selectAttempt = `SELECT a.id,a.exam_id,a.started,a.deadline,a.finished,a.correct,a.content,a.answers,u.name,u.email
FROM attempts a JOIN users u ON a.user_id=u.id `

func (t *attempt) scan(row interface{ Scan(...any) error }) error {
	var content, answers []byte
	err := row.Scan(&t.id, &t.examID, &t.started, &t.deadline, &t.finished, &t.correct, &content, &answers, &t.name, &t.email)
	if err != nil {
		return err
	}
	if err = json.Unmarshal(content, &t.exam); err != nil {
		return err
	}
	return json.Unmarshal(answers, &t.answers)
}

func (t *attempt) finish(tx *sql.Tx, now int64) error {
	score := int64(0)
	for i, v := range t.answers {
		if v != nil && *v == *t.exam.Questions[i].Correct {
			score++
		}
	}
	end := min(now, t.deadline)
	t.finished = &end
	t.correct = &score
	_, err := tx.Exec("UPDATE attempts SET finished=?,correct=? WHERE id=?", end, score, t.id)
	return err
}

func (t attempt) info() platform.Object {
	s := t.exam.summary()
	answered := 0
	for _, v := range t.answers {
		if v != nil {
			answered++
		}
	}
	s["id"] = t.id
	s["exam_id"] = t.examID
	s["started"] = t.started
	s["deadline"] = t.deadline
	s["finished"] = t.finished
	s["correct"] = t.correct
	s["answered"] = answered
	return s
}

func (t attempt) details(now int64) platform.Object {
	s := t.info()
	s["serverTime"] = now
	s["answers"] = t.answers
	if t.finished != nil {
		s["questions"] = t.exam.Questions
	} else {
		questions := []platform.Object{}
		for _, q := range t.exam.Questions {
			questions = append(questions, platform.Object{"prompt": q.Prompt, "choices": q.Choices})
		}
		s["questions"] = questions
	}
	return s
}

func (a *Service) History(r *http.Request, u platform.Principal) (any, error) {
	tx, err := a.DB.BeginTx(r.Context(), nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	now := a.Now()
	query := selectAttempt
	var args []any
	if u.Role == "student" {
		query += "WHERE a.user_id=? "
		args = append(args, u.ID)
	}
	rows, err := tx.Query(query+"ORDER BY a.id DESC", args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	list := []platform.Object{}
	for rows.Next() {
		var t attempt
		if err = t.scan(rows); err != nil {
			return nil, err
		}
		if t.finished == nil && now >= t.deadline {
			if err = t.finish(tx, now); err != nil {
				return nil, err
			}
		}
		s := t.info()
		if u.Role == "admin" {
			s["name"] = t.name
			s["email"] = t.email
		}
		list = append(list, s)
	}
	if err = rows.Err(); err != nil {
		return nil, err
	}
	return list, tx.Commit()
}

func start(tx *sql.Tx, id, uid, now int64) (attempt, error) {
	var t attempt
	err := t.scan(tx.QueryRow(selectAttempt+"WHERE a.user_id=? AND a.exam_id=? AND a.finished IS NULL", uid, id))
	if err == nil {
		if now < t.deadline {
			return t, nil
		}
		if err = t.finish(tx, now); err != nil {
			return t, err
		}
	} else if err != sql.ErrNoRows {
		return t, err
	}
	unavailable := platform.Error(404, "Exam unavailable")
	var content string
	if err = tx.QueryRow("SELECT content FROM exams WHERE id=?", id).Scan(&content); err != nil {
		return t, platform.Missing(err, unavailable)
	}
	t = attempt{started: now, examID: id}
	if err = json.Unmarshal([]byte(content), &t.exam); err != nil {
		return t, err
	}
	if !*t.exam.Published {
		return t, unavailable
	}
	t.answers = make([]*int, len(t.exam.Questions))
	raw, _ := json.Marshal(t.answers)
	t.deadline = now + int64(t.exam.Minutes)*60
	res, err := tx.Exec("INSERT INTO attempts(user_id,exam_id,content,started,deadline,answers) VALUES(?,?,?,?,?,?)", uid, id, content, now, t.deadline, string(raw))
	if err != nil {
		return t, err
	}
	t.id, err = res.LastInsertId()
	return t, err
}

func (a *Service) Attempt(r *http.Request, u platform.Principal) (any, error) {
	id, err := platform.Positive(r.PathValue("id"))
	if err != nil {
		return nil, err
	}
	var d struct {
		Answers []*int
		Submit  *bool
	}
	if r.Method == "PUT" {
		if platform.Decode(r, &d) != nil || d.Submit == nil || len(d.Answers) < 1 || len(d.Answers) > 100 {
			return nil, platform.Invalid
		}
		for _, v := range d.Answers {
			if v != nil && (*v < 0 || *v > 3) {
				return nil, platform.Invalid
			}
		}
	}
	// BEGIN IMMEDIATE serializes starts, saves and grading before reading the clock.
	tx, err := a.DB.BeginTx(r.Context(), nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	now := a.Now()
	var t attempt
	if r.Method == "POST" {
		t, err = start(tx, id, u.ID, now)
		if err != nil {
			return nil, err
		}
	} else {
		err = t.scan(tx.QueryRow(selectAttempt+"WHERE a.id=? AND a.user_id=?", id, u.ID))
		if err != nil {
			return nil, platform.Missing(err, platform.Error(404, "Attempt not found"))
		}
		if t.finished == nil {
			if now < t.deadline && d.Submit != nil {
				if len(d.Answers) != len(t.answers) {
					return nil, platform.Error(422, "Answer count mismatch")
				}
				t.answers = d.Answers
				raw, _ := json.Marshal(t.answers)
				if _, err = tx.Exec("UPDATE attempts SET answers=? WHERE id=?", string(raw), id); err != nil {
					return nil, err
				}
			}
			if now >= t.deadline || (d.Submit != nil && *d.Submit) {
				if err = t.finish(tx, now); err != nil {
					return nil, err
				}
			}
		}
	}
	return t.details(now), tx.Commit()
}
