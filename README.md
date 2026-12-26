# StudyHelp backend

One Go API serves the [student site](https://github.com/mahmudrafi24/study-help) and [admin site](https://github.com/mahmudrafi24/study-help-admin). It stores accounts, sessions, exams and attempts in SQLite. The server controls deadlines, checks permissions and grades answers. Neither website needs database credentials.

## Run locally

Install **Go 1.26 or newer**, a C compiler such as GCC or Clang, and Git. The SQLite driver uses CGO and bundles SQLite. You don't need Python or a separate database server.

### Quick start with both websites

If all three repositories are already side by side, run these commands from `study-help-backend/` (the folder containing `go.mod`). For a fresh install, follow [First-time setup](#first-time-setup) first.

```bash
go mod download
go run ./cmd/api dev
```

For new signups, first [configure email or local test codes](#student-email-verification). Keep the terminal open. On subsequent runs, just run `go run ./cmd/api dev`. Press **Ctrl+C** to stop all three servers.

| Service | Local URL |
| --- | --- |
| Student site | [localhost:5173](http://localhost:5173) |
| Admin site | [localhost:5174](http://localhost:5174) |
| API health check | [localhost:8000/health](http://localhost:8000/health) |
| API guide | [localhost:8000/docs](http://localhost:8000/docs) |

### Student email verification

New students need a six-digit email code before they can log in. Existing accounts and administrator creation are unchanged. Configure email **before starting the API**. In Bash, replace the example values with your provider's authenticated STARTTLS settings.

```bash
unset STUDY_OTP_CONSOLE
export SMTP_HOST=smtp.example.com
export SMTP_PORT=587
export SMTP_USER=sender@example.com
export SMTP_FROM=sender@example.com
read -rsp 'SMTP password: ' SMTP_PASSWORD
echo
export SMTP_PASSWORD
go run ./cmd/api dev
```

The server uses SMTP PLAIN authentication after STARTTLS. Use your provider's SMTP credential or app password. Keep it on the backend. The API reads environment variables from the shell and does not load a .env file automatically. Missing SMTP settings disable new signups.

For local testing only, this command prints codes to the API terminal instead of sending email. Never enable console delivery on a shared or production server.

```bash
STUDY_OTP_CONSOLE=1 go run ./cmd/api dev
```

In the student site, select **Sign up**, submit your details, and enter the code in the same browser tab. It expires after ten minutes or five incorrect guesses. To replace it, submit the signup form again after one minute. Verification opens the login page. Enter your password to start a session.

### First-time setup

From a common parent directory, clone any missing repositories. The `dev` command looks for `../study-help/index.html` and `../study-help-admin/index.html` relative to the backend directory.

```bash
git clone https://github.com/mahmudrafi24/study-help.git
git clone https://github.com/mahmudrafi24/study-help-admin.git
git clone https://github.com/mahmudrafi24/study-help-backend.git
# Build the two Next.js sites with Node.js 22+.
(cd study-help && npm ci && npm run build)
(cd study-help-admin && npm ci && npm run build)
cd study-help-backend
go mod download
```

The API creates `study.db` and applies the embedded SQLite schema automatically. If you already have an administrator and exams, skip the next two commands.

```bash
go run ./cmd/api admin
go run ./cmd/api seed
```

- `admin` prompts for a name, email and hidden password of 12–128 characters. There is no default admin.
- `seed` adds four practice exams only when the exam bank is empty. Skip it to write your own questions.

Start the project with `go run ./cmd/api dev`, then try the exam workflow.

1. Open [Admin](http://localhost:5174), sign in and open **Exam bank**. Create an exam or edit a sample. Select **Published to students** and save.
2. Open [Student](http://localhost:5173), choose **Student**, and sign up with a different email. Verify the code and sign in. Start an exam, select an answer and refresh to check that it was saved.
3. Submit the exam to see the score and explanations. Check the attempt in the admin dashboard.

Use `localhost` consistently in the browser. If sign-in reports the wrong site, check the role, hostname and port. If you see an empty bank unexpectedly, check the working directory and `STUDY_DB`.

### Run only the API

From `study-help-backend/`, run the following commands. This mode works without either website repository. Stop any running `dev` server first because both modes use port 8000.

```bash
go mod download
go run ./cmd/api
```

In a second terminal, check the API.

```bash
curl http://localhost:8000/health
```

Expect `{"status":"ok"}`. Press **Ctrl+C** in the server terminal to stop it.

### Optional background worker

In a separate terminal, open the same backend directory and run the worker alongside either server mode.

```bash
go run ./cmd/worker
```

The worker removes expired sessions at startup and every hour. Login also removes expired sessions, so the API works without the worker. If you set `STUDY_DB`, use the same absolute path in both terminals.

## Upgrading from Python

Stop the old API and back up the database before switching. Use the same `STUDY_DB` path. The Go service uses the original tables, scrypt password format, session digests and JSON snapshots. Existing users can sign in without resetting passwords. You don't need to create another admin or seed again. The frontend settings and routes stay the same. The former FastAPI Swagger page is replaced by this guide at [GET /docs](http://localhost:8000/docs).

## API reference

Send JSON bodies with `Content-Type: application/json`. Only login returns `{"token":"…"}`. Send `Authorization: Bearer <token>` on protected requests. Sessions last 24 hours. Successful mutations without a response object return JSON `null`.

| Access | Method and path | Request or result |
| --- | --- | --- |
| Public | GET /health | Database connectivity |
| Public | GET /exams | Published summaries with id, subject, title, minutes and count |
| Student site | POST /register | name, email, password → challenge (202) |
| Student site | POST /register/verify | challenge, code (six-digit string) → verified (201) |
| Either site | POST /login | email, password → token for the matching site |
| Signed in | GET /me | id, name, email, role |
| Signed in | PUT /password | current, password → revokes all sessions |
| Either site | POST /logout | Revokes the supplied token |
| Student | POST /exams/{id}/start | Starts or resumes an attempt |
| Student | GET /attempts | Own history, newest first |
| Student | GET /attempts/{id} | Saved answers, questions and timing |
| Student | PUT /attempts/{id} | Full answers array and submit flag → updated attempt |
| Admin | GET /admin/exams | Full bank including drafts, keys, IDs and revisions |
| Admin | POST /admin/exams | Exam body → id (201) |
| Admin | PUT /admin/exams/{id} | Full exam body plus current revision |
| Admin | DELETE /admin/exams/{id}?revision=1 | Deletes only the matching revision |
| Admin | GET /admin/students | Student IDs, names, emails and active status |
| Admin | PUT /admin/students/{id}?active=false | Suspends and revokes sessions. Use true to restore access |
| Admin | GET /admin/attempts | All attempts with student names and emails |

For example, try a seeded exam from Bash with curl and jq. Use a verified test account and replace 1 with a published exam ID from the catalog.

```bash
api=http://localhost:8000
curl -fsS "$api/exams"
token=$(curl -fsS "$api/login" -H 'Content-Type: application/json' \
  -d '{"email":"demo@example.org","password":"local-demo-only-123"}' | jq -er .token)
auth="Authorization: Bearer $token"
attempt=$(curl -fsS -X POST "$api/exams/1/start" -H "$auth")
id=$(jq -r .id <<< "$attempt")
body=$(jq -c '{answers: (.answers | .[0] = 0), submit: false}' <<< "$attempt")
curl -fsS -X PUT "$api/attempts/$id" -H "$auth" -H 'Content-Type: application/json' -d "$body"
```

### Publishing and grading

An exam has a subject and title of 1–100 characters each, a duration of 1–240 minutes and 1–100 questions. Each prompt, choice and explanation must contain 1–2,000 characters. Provide four distinct choices. The first choice is index 0.

```json
{
  "subject": "Math",
  "title": "Addition",
  "minutes": 5,
  "published": true,
  "questions": [
    {"prompt": "What is 2 + 3?", "choices": ["3", "4", "5", "6"],
     "correct": 2, "explanation": "Adding three to two gives five."}
  ]
}
```

For this exam, save with `{"answers":[2],"submit":false}` or finish with `{"answers":[2],"submit":true}`. Use `null` for unanswered questions. Each save replaces the entire array, so use one tab per attempt.

- Starting snapshots the exam. Subsequent edits, unpublishing or deletion leave existing attempts intact. Only one attempt per student and exam can be open.
- Attempt details include `serverTime`, `started` and `deadline` as Unix seconds. While open, `finished` and `correct` are null and questions omit keys and explanations.
- At or after the deadline, the next access grades the last saved answers. Late changes are ignored. Finished attempts expose explanations and the number correct out of `count`. Starting again creates a fresh attempt if the exam is still published.

API errors include a `detail` message. **401** means sign in again, **403** means check role or site, **404** means unavailable or inaccessible, **409** means duplicate email or stale revision, and **422** means invalid input. Reload the exam bank before retrying a conflicting edit.

## Configuration and deployment

Set environment variables in the shell or service manager. Use the same database path for all commands.

| Variable | Default | Meaning |
| --- | --- | --- |
| STUDY_DB | study.db | Writable SQLite file on persistent storage |
| STUDY_ADDR | 127.0.0.1:8000 | API listen address |
| STUDENT_ORIGIN | http://localhost:5173 | Exact student website origin |
| ADMIN_ORIGIN | http://localhost:5174 | Exact admin website origin |

Build with `go build -o studyhelp ./cmd/api` and run `./studyhelp serve`. The schema and examples are embedded. Deploy the static sites separately. Set each site's `apiURL` in `config.js` and the student site's `adminURL`. Use distinct origins without trailing slashes. Keep secrets and the database outside both sites.

Use HTTPS and rate limits for login and registration at a reverse proxy. The API limits JSON requests to 16 MiB. Browsers keep tokens in sessionStorage. The database stores token digests and salted scrypt password hashes. Restrict database file access and use SQLite online backups.

This setup targets one API host and a small study group. History and bank queries return all matching records. There is no password recovery. Establish recovery, privacy and retention procedures before using real student data.

## Development

```bash
go test ./...
go test -race ./...
go vet ./...
```

Tests use a temporary SQLite file and a controlled clock. They cover authentication, concurrent starts, exam revisions, answer privacy, scoring, expiry and session revocation.

| File | Responsibility |
| --- | --- |
| cmd/api | API, admin and seed commands, Chi router and browser headers |
| cmd/worker | Optional hourly session cleanup |
| internal/user | Accounts, password hashing, authentication and student access |
| internal/quiz | Exams, practice data, attempts, scoring and history |
| internal/platform | SQLite setup, environment helpers, JSON responses and role checks |
| internal/course, internal/enrollment, internal/payment | Reserved packages without API endpoints |
| migrations/*.sql | Embedded SQLite schema applied on startup |

Register routes in `cmd/api/routes.go`. Public endpoints sit outside the authenticated group. Account routes require a session. Student routes and the `/admin` subrouter also require the corresponding role.
