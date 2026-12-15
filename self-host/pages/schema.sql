CREATE TABLE IF NOT EXISTS invitations (
    id TEXT PRIMARY KEY,
    round TEXT NOT NULL,
    offer BLOB NOT NULL,
    answer BLOB,
    expires INTEGER NOT NULL
);
