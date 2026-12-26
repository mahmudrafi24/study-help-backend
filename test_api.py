import os
import tempfile
from pathlib import Path
from unittest.mock import patch

from fastapi.testclient import TestClient

temp = tempfile.TemporaryDirectory()
os.environ["STUDY_DB"] = str(Path(temp.name) / "test.db")
import app

client = TestClient(app.app)
owner = dict(name="Test Admin", email="owner@example.org", password="for-testing-only")
app.create_user(app.Registration(**owner), "admin")
login = dict(email=owner["email"], password=owner["password"])
assert client.post("/login", headers={"Origin": app.STUDENT}, json=login).status_code == 403
admin = {"Authorization": "Bearer " + client.post("/login", json=login).json()["token"]}


def register(email):
    data = dict(owner, name="Test Student", email=email)
    assert client.post("/register", json=dict(data, role="admin")).status_code == 422
    return {"Authorization": "Bearer " + client.post("/register", json=data).json()["token"]}


student = register("student@example.org")
other = register("other@example.org")
assert client.get("/admin/exams", headers=student).status_code == 403
assert client.get("/admin/students").status_code == 401
sample = app.json.loads(Path("examples.json").read_text())[0]
sample["published"] = False
key = client.post("/admin/exams", headers=admin, json=sample).json()["id"]
url = f"/admin/exams/{key}"
start = f"/exams/{key}/start"
assert client.get("/exams").json() == []
assert client.post(start, headers=student).status_code == 404
sample.update(published=True, revision=1)
assert client.put(url, headers=admin, json=sample).is_success
assert client.put(url, headers=admin, json=sample).status_code == 409
assert "questions" not in client.get("/exams").json()[0]
item = client.post(start, headers=student).json()
assert set(item["questions"][0]) == {"prompt", "choices"}
attempt = "/attempts/" + str(item["id"])
assert client.get(attempt, headers=other).status_code == 404
answers = [q["correct"] for q in sample["questions"]]
assert client.put(attempt, headers=student, json=dict(answers=[4], submit=True)).status_code == 422
client.put(attempt, headers=student, json=dict(answers=answers, submit=False)).raise_for_status()
assert client.post(start, headers=student).json()["answers"] == answers
sample.update(revision=2, title="New title")
sample["questions"][0]["correct"] = (answers[0]+1) % 4
client.put(url, headers=admin, json=sample).raise_for_status()
result = client.put(attempt, headers=student, json=dict(answers=answers, submit=True)).json()
assert result["title"] == item["title"] and result["correct"] == len(answers)
assert result["questions"][0]["explanation"]
second = client.post(start, headers=student).json()
client.delete(url+"?revision=3", headers=admin).raise_for_status()
with patch("app.now", return_value=second["deadline"]):
    late = client.put(f"/attempts/{second['id']}", headers=student, json=dict(answers=answers, submit=True))
    assert late.json()["correct"] == 0
assert client.get("/admin/attempts", headers=admin).json()[1]["correct"] == len(answers)
assert len(client.get("/attempts", headers=student).json()) == 2
assert not client.get("/attempts", headers=other).json()
student_id = client.get("/me", headers=student).json()["id"]
client.put(f"/admin/students/{student_id}?active=false", headers=admin).raise_for_status()
assert client.get("/me", headers=student).status_code == 401
print("Passed access, publishing, persistence, grading, expiry and history checks.")
client.put("/password", headers=other, json={"current": owner["password"], "password": "another-test-only"}).raise_for_status()
assert client.get("/me", headers=other).status_code == 401
print("Passed password change and session invalidation.")
