CREATE TABLE IF NOT EXISTS pending_signups (
    email TEXT PRIMARY KEY,
    name TEXT NOT NULL,
    password_hash TEXT NOT NULL,
    challenge_hash TEXT UNIQUE NOT NULL,
    code_hash TEXT NOT NULL,
    sent_at INTEGER NOT NULL,
    remaining INTEGER NOT NULL DEFAULT 5
);
