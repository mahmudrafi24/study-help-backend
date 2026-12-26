# StudyHelp API

This is the source of truth for [student practice](https://github.com/mahmudrafi24/study-help) and [exam administration](https://github.com/mahmudrafi24/study-help-admin). Both sites are independent static apps. Only this Python service accesses SQLite, checks access, enforces deadlines and grades answers.

## Local setup

Use Python 3.12 and Git. Clone the three repositories as siblings. Run these commands in Bash from an empty parent directory.

```bash
git clone https://github.com/mahmudrafi24/study-help.git
git clone https://github.com/mahmudrafi24/study-help-admin.git
git clone https://github.com/mahmudrafi24/study-help-backend.git
cd study-help-backend
python3 -m venv .venv
.venv/bin/python -m pip install -r requirements.txt
.venv/bin/python app.py admin
.venv/bin/python app.py seed
.venv/bin/python dev.py
```

Choose the administrator name, email and a unique password of at least 12 characters at the prompt. No default administrator exists. Skip the seed command to start with an empty question bank. It adds four original practice exams with 16 questions to an empty bank.

- [Student website](http://localhost:5173) — select Student, then Sign up with a different email.
- [Admin website](http://localhost:5174) — sign in, open Exam bank, create or edit an exam, check Published to students and save.
- [API documentation](http://localhost:8000/docs) — inspect the request and response schemas.

Use localhost in the browser so that the origins match. Stop all three local processes with Ctrl+C. To run the API independently, use `.venv/bin/python -m uvicorn app:app --host 127.0.0.1 --port 8000`. Run commands from this directory so the default study.db location stays consistent.

## Data and access

Each exam has a subject, title, time limit and up to 100 single-answer questions with four distinct choices and an explanation. The catalog is public. Students must sign in to start. Questions and correct answers are snapshotted when an attempt starts. Students see the answer key only after submission or expiry. Each choice saves to the API. At the deadline the last saved answers determine the score. Expired attempts are finalized on the next access. Only one attempt per student and exam can be open at a time. Use one tab per attempt to avoid overwriting answers.

Unpublishing or deleting an exam prevents new starts. It keeps existing attempts available for completion and review. Edits use a revision check. The admin site lists scores, student emails and account status. Suspending a student revokes sessions. Registration creates only students. Use the command line to create administrators. Password changes require the current password and invalidate all sessions. There is no email verification or email password reset.

## Independent deployment

| Setting | Default | Purpose |
| --- | --- | --- |
| STUDENT_ORIGIN | http://localhost:5173 | Student website origin without trailing slash |
| ADMIN_ORIGIN | http://localhost:5174 | Separate admin website origin without trailing slash |
| STUDY_DB | study.db | Writable SQLite path on persistent disk |

Set these environment variables on the API host, including when running admin and seed commands. Deploy each frontend independently with its own config.js pointing to the API. Set adminURL on the student site. No secret belongs in either frontend. Browser sessions use a 24-hour opaque bearer token in sessionStorage. The API stores only a token digest and salted scrypt password hashes.

Use a persistent server for the API, with HTTPS, request size limits and rate limits on registration and sign-in at the reverse proxy. Keep the database outside the static websites and use SQLite online backups. The included dev server is for local testing only. Avoid real student data until account recovery, access and retention policies are in place. This version targets a small study group. It loads the full history and exam bank. Add pagination and migrate to a shared database before running multiple API hosts.

## Test

```bash
.venv/bin/python -m pip install httpx==0.28.1
.venv/bin/python test_api.py
```

The test uses a temporary database and exercises roles, drafts, conflict handling, scoring, timeouts, preserved history and session revocation.
