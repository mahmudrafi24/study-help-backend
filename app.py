"""StudyHelp API. Run python app.py --help for database administration."""
import argparse
import getpass
import hashlib
import json
import os
import re
import secrets
import sqlite3
import time
from contextlib import contextmanager
from pathlib import Path
from typing import Annotated

from fastapi import Depends, FastAPI, HTTPException, Request
from fastapi.middleware.cors import CORSMiddleware
from pydantic import BaseModel, ConfigDict, Field, StringConstraints, field_validator

DB = os.getenv("STUDY_DB", "study.db")
STUDENT = os.getenv("STUDENT_ORIGIN", "http://localhost:5173")
ADMIN = os.getenv("ADMIN_ORIGIN", "http://localhost:5174")
if STUDENT == ADMIN or "*" in (STUDENT, ADMIN):
    raise ValueError("Provide two distinct, exact website origins.")

app = FastAPI(title="StudyHelp", version="1.0")
app.add_middleware(CORSMiddleware, allow_origins=[STUDENT, ADMIN],
                   allow_methods=["GET", "POST", "PUT", "DELETE"],
                   allow_headers=["Authorization", "Content-Type"])


@contextmanager
def connection():
    db = sqlite3.connect(DB, timeout=10)
    db.row_factory = sqlite3.Row
    db.execute("PRAGMA foreign_keys = ON")
    try:
        with db:
            yield db
    finally:
        db.close()


def initialize():
    with connection() as db:
        db.executescript("""
        PRAGMA journal_mode = WAL;
        CREATE TABLE IF NOT EXISTS users (
            id INTEGER PRIMARY KEY, name TEXT NOT NULL, email TEXT UNIQUE NOT NULL,
            password TEXT NOT NULL, role TEXT NOT NULL, active INTEGER DEFAULT 1
        );
        CREATE TABLE IF NOT EXISTS sessions (
            token TEXT PRIMARY KEY, user_id INTEGER REFERENCES users, expires INTEGER NOT NULL
        );
        CREATE TABLE IF NOT EXISTS exams (
            id INTEGER PRIMARY KEY AUTOINCREMENT, content TEXT NOT NULL,
            revision INTEGER NOT NULL DEFAULT 1
        );
        CREATE TABLE IF NOT EXISTS attempts (
            id INTEGER PRIMARY KEY, user_id INTEGER REFERENCES users, exam_id INTEGER NOT NULL,
            content TEXT NOT NULL, started INTEGER NOT NULL, deadline INTEGER NOT NULL,
            answers TEXT NOT NULL, finished INTEGER, correct INTEGER
        );
        CREATE UNIQUE INDEX IF NOT EXISTS one_open ON attempts(user_id,exam_id)
            WHERE finished IS NULL;
        CREATE INDEX IF NOT EXISTS personal_history ON attempts(user_id,id);
        """)


initialize()


def now():
    return int(time.time())


def require(condition, code=400, message="Invalid request"):
    if not condition:
        raise HTTPException(code, message)


class Input(BaseModel):
    model_config = ConfigDict(extra="forbid")


class Credentials(Input):
    email: str = Field(max_length=254)
    password: str = Field(min_length=12, max_length=128)

    @field_validator("email")
    @classmethod
    def normalize(cls, value):
        value = value.strip().lower()
        if not re.fullmatch(r"[^@\s]+@[^@\s]+\.[^@\s]+", value):
            raise ValueError("Enter a valid email address")
        return value


class Registration(Credentials):
    name: Annotated[str, StringConstraints(strip_whitespace=True, min_length=1, max_length=80)]


def password_hash(password, salt):
    return hashlib.scrypt(password.encode(), salt=salt, n=2**15, r=8, p=3,
                          maxmem=64*1024**2).hex()


def encode_password(password):
    salt = secrets.token_bytes(16)
    return salt.hex() + ":" + password_hash(password, salt)


def create_user(data, role):
    encoded = encode_password(data.password)
    with connection() as db:
        try:
            return db.execute("INSERT INTO users(name,email,password,role) VALUES(?,?,?,?)",
                              (data.name, data.email, encoded, role)).lastrowid
        except sqlite3.IntegrityError:
            raise HTTPException(409, "Email already registered")


def digest(token):
    return hashlib.sha256(token.encode()).hexdigest()


def session(user_id):
    token = secrets.token_urlsafe(32)
    with connection() as db:
        db.execute("DELETE FROM sessions WHERE expires<=?", (now(),))
        db.execute("INSERT INTO sessions VALUES(?,?,?)", (digest(token), user_id, now()+86400))
    return {"token": token}


def allowed_origin(request, role):
    origin = request.headers.get("origin")
    require(not origin or origin == (ADMIN if role == "admin" else STUDENT),
            403, "Use the correct sign-in site")


def token_id(request):
    return digest(request.headers.get("authorization", "").removeprefix("Bearer "))


def current(request: Request):
    with connection() as db:
        row = db.execute("""SELECT id,name,email,role FROM sessions JOIN users ON user_id=id
                            WHERE token=? AND expires>? AND active=1""",
                         (token_id(request), now())).fetchone()
        require(row, 401, "Please sign in again")
        allowed_origin(request, row["role"])
        return dict(row)


def student(user=Depends(current)):
    require(user["role"] == "student", 403, "Student account required")
    return user["id"]


def admin(user=Depends(current)):
    require(user["role"] == "admin", 403, "Administrator access required")


@app.middleware("http")
async def private_responses(request, call_next):
    response = await call_next(request)
    response.headers["Cache-Control"] = "no-store"
    return response


@app.post("/register", status_code=201)
def register(data: Registration, request: Request):
    allowed_origin(request, "student")
    return session(create_user(data, "student"))


@app.post("/login")
def login(data: Credentials, request: Request):
    with connection() as db:
        row = db.execute("SELECT * FROM users WHERE email=?", (data.email,)).fetchone()
    salt, expected = row["password"].split(":") if row else ("00"*16, "00"*64)
    actual = password_hash(data.password, bytes.fromhex(salt))
    require(secrets.compare_digest(actual, expected) and row and row["active"],
            401, "Check your email and password or contact your administrator")
    allowed_origin(request, row["role"])
    return session(row["id"])


class PasswordChange(Input):
    current: str = Field(max_length=128)
    password: str = Field(min_length=12, max_length=128)


@app.put("/password")
def change_password(data: PasswordChange, user=Depends(current)):
    with connection() as db:
        encoded = db.execute("SELECT password FROM users WHERE id=?", (user["id"],)).fetchone()[0]
        salt, expected = encoded.split(":")
        require(secrets.compare_digest(password_hash(data.current, bytes.fromhex(salt)), expected),
                403, "Current password is incorrect")
        updated = db.execute("UPDATE users SET password=? WHERE id=? AND password=?",
                             (encode_password(data.password), user["id"], encoded))
        require(updated.rowcount, 409, "Password changed elsewhere")
        db.execute("DELETE FROM sessions WHERE user_id=?", (user["id"],))


@app.post("/logout")
def logout(request: Request):
    with connection() as db:
        db.execute("DELETE FROM sessions WHERE token=?", (token_id(request),))


@app.get("/me")
def me(user=Depends(current)):
    return user


Title = Annotated[str, StringConstraints(strip_whitespace=True, min_length=1, max_length=100)]
Text = Annotated[str, StringConstraints(strip_whitespace=True, min_length=1, max_length=2000)]
Answer = Annotated[int, Field(strict=True, ge=0, le=3)]


class Question(Input):
    prompt: Text
    choices: list[Text] = Field(min_length=4, max_length=4)
    correct: Answer
    explanation: Text

    @field_validator("choices")
    @classmethod
    def unique(cls, choices):
        if len(set(choices)) != 4:
            raise ValueError("Each answer choice must be different")
        return choices


class Exam(Input):
    subject: Title
    title: Title
    minutes: int = Field(strict=True, ge=1, le=240)
    published: bool = Field(strict=True)
    questions: list[Question] = Field(min_length=1, max_length=100)


class Edit(Exam):
    revision: int


def summary(content):
    return {**{k: content[k] for k in ("subject", "title", "minutes")},
            "count": len(content["questions"])}


def find_exam(db, exam_id):
    row = db.execute("SELECT * FROM exams WHERE id=?", (exam_id,)).fetchone()
    require(row, 404, "Exam unavailable")
    return dict(json.loads(row["content"]), id=row["id"], revision=row["revision"])


@app.get("/exams")
def catalog():
    with connection() as db:
        return [dict(summary(exam), id=row["id"]) for row in db.execute("SELECT * FROM exams")
                if (exam := json.loads(row["content"]))["published"]]


@app.get("/admin/exams", dependencies=[Depends(admin)])
def bank():
    with connection() as db:
        return [dict(json.loads(row["content"]), id=row["id"], revision=row["revision"])
                for row in db.execute("SELECT * FROM exams ORDER BY id DESC")]


@app.post("/admin/exams", dependencies=[Depends(admin)], status_code=201)
def create(data: Exam):
    with connection() as db:
        return {"id": db.execute("INSERT INTO exams(content) VALUES(?)",
                                 (data.model_dump_json(),)).lastrowid}


@app.put("/admin/exams/{exam_id}", dependencies=[Depends(admin)])
def edit(exam_id: int, data: Edit):
    with connection() as db:
        cursor = db.execute("UPDATE exams SET content=?, revision=revision+1 WHERE id=? AND revision=?",
                            (data.model_dump_json(exclude={"revision"}), exam_id, data.revision))
        require(cursor.rowcount, 409, "Exam changed elsewhere. Reload before editing.")


@app.delete("/admin/exams/{exam_id}", dependencies=[Depends(admin)])
def delete(exam_id: int, revision: int):
    with connection() as db:
        cursor = db.execute("DELETE FROM exams WHERE id=? AND revision=?", (exam_id, revision))
        require(cursor.rowcount, 409, "Exam changed elsewhere. Reload before deleting.")


@app.get("/admin/students", dependencies=[Depends(admin)])
def students():
    with connection() as db:
        return [dict(r) for r in db.execute(
            "SELECT id,name,email,active FROM users WHERE role='student' ORDER BY id DESC")]


@app.put("/admin/students/{user_id}", dependencies=[Depends(admin)])
def set_access(user_id: int, active: bool):
    with connection() as db:
        cursor = db.execute("UPDATE users SET active=? WHERE id=? AND role='student'", (active, user_id))
        require(cursor.rowcount, 404, "Student not found")
        if not active:
            db.execute("DELETE FROM sessions WHERE user_id=?", (user_id,))


def finish(db, row, timestamp):
    answers = json.loads(row["answers"])
    questions = json.loads(row["content"])["questions"]
    correct = sum(answer == q["correct"] for answer, q in zip(answers, questions))
    db.execute("UPDATE attempts SET finished=?,correct=? WHERE id=? AND finished IS NULL",
               (min(row["deadline"], timestamp), correct, row["id"]))


def attempt_info(row):
    return {**summary(json.loads(row["content"])),
            **{k: row[k] for k in ("id", "exam_id", "started", "deadline", "finished", "correct")},
            "answered": sum(a is not None for a in json.loads(row["answers"]))}


def history(user_id=None):
    with connection() as db:
        db.execute("BEGIN IMMEDIATE")
        for row in db.execute("SELECT * FROM attempts WHERE finished IS NULL AND deadline<=?", (now(),)):
            finish(db, row, row["deadline"])
        if user_id is not None:
            rows = db.execute("SELECT * FROM attempts WHERE user_id=? ORDER BY id DESC", (user_id,))
            return [attempt_info(row) for row in rows]
        return [dict(attempt_info(row), name=row["name"], email=row["email"]) for row in
                db.execute("SELECT a.*,u.name,u.email FROM attempts a JOIN users u ON a.user_id=u.id ORDER BY a.id DESC")]


@app.get("/attempts")
def mine(user_id=Depends(student)):
    return history(user_id)


@app.get("/admin/attempts", dependencies=[Depends(admin)])
def all_attempts():
    return history()


def details(row):
    exam = json.loads(row["content"])
    questions = exam["questions"]
    if row["finished"] is None:
        questions = [{"prompt": q["prompt"], "choices": q["choices"]} for q in questions]
    return dict(attempt_info(row), questions=questions, answers=json.loads(row["answers"]),
                serverTime=now())


@app.post("/exams/{exam_id}/start")
def start(exam_id: int, user_id=Depends(student)):
    with connection() as db:
        db.execute("BEGIN IMMEDIATE")
        active = db.execute("SELECT * FROM attempts WHERE user_id=? AND exam_id=? AND finished IS NULL",
                            (user_id, exam_id)).fetchone()
        if active:
            if active["deadline"] > now():
                return details(active)
            finish(db, active, now())
        exam = find_exam(db, exam_id)
        require(exam["published"], 404, "Exam unavailable")
        timestamp = now()
        attempt_id = db.execute("""INSERT INTO attempts(user_id,exam_id,content,started,deadline,answers)
                                    VALUES(?,?,?,?,?,?)""",
                                (user_id, exam_id, json.dumps(exam), timestamp,
                                 timestamp + exam["minutes"]*60, json.dumps([None]*len(exam["questions"])))).lastrowid
        return details(db.execute("SELECT * FROM attempts WHERE id=?", (attempt_id,)).fetchone())


class Progress(Input):
    answers: list[Answer | None] = Field(min_length=1, max_length=100)
    submit: bool = Field(strict=True)


def attempt(attempt_id, user_id, data=None):
    with connection() as db:
        db.execute("BEGIN IMMEDIATE")
        sql = "SELECT * FROM attempts WHERE id=? AND user_id=?"
        row = db.execute(sql, (attempt_id, user_id)).fetchone()
        require(row, 404, "Attempt not found")
        timestamp = now()
        if row["finished"] is None:
            if timestamp >= row["deadline"]:
                finish(db, row, timestamp)
            elif data:
                require(len(data.answers) == len(json.loads(row["answers"])), 422, "Answer count mismatch")
                db.execute("UPDATE attempts SET answers=? WHERE id=?", (json.dumps(data.answers), attempt_id))
                if data.submit:
                    finish(db, db.execute(sql, (attempt_id, user_id)).fetchone(), timestamp)
        return details(db.execute(sql, (attempt_id, user_id)).fetchone())


@app.get("/attempts/{attempt_id}")
def resume(attempt_id: int, user_id=Depends(student)):
    return attempt(attempt_id, user_id)


@app.put("/attempts/{attempt_id}")
def save(attempt_id: int, data: Progress, user_id=Depends(student)):
    return attempt(attempt_id, user_id, data)


if __name__ == "__main__":
    parser = argparse.ArgumentParser()
    parser.add_argument("command", choices=["admin", "seed"])
    if parser.parse_args().command == "admin":
        credentials = Registration(name=input("Name: "), email=input("Email: "),
                                   password=getpass.getpass("Password (12–128 characters): "))
        create_user(credentials, "admin")
        print("Administrator created.")
    else:
        samples = json.loads(Path(__file__).with_name("examples.json").read_text())
        with connection() as db:
            if db.execute("SELECT 1 FROM exams").fetchone():
                raise SystemExit("Seed skipped. Exam bank already contains data.")
            db.executemany("INSERT INTO exams(content) VALUES(?)",
                           [(Exam.model_validate(exam).model_dump_json(),) for exam in samples])
        print(f"Added {len(samples)} practice exams.")
