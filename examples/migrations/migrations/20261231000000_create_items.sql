-- +velsu Up
CREATE TABLE IF NOT EXISTS items (
	id TEXT PRIMARY KEY,
	name TEXT NOT NULL,
	created_at TEXT NOT NULL
);

-- +velsu Down
DROP TABLE IF EXISTS items;
