-- Shared management data. The devices directory is the device registry.
CREATE TABLE user (
    id       INTEGER PRIMARY KEY,
    username TEXT    NOT NULL UNIQUE COLLATE NOCASE,
    password TEXT    NOT NULL,
    role     TEXT    NOT NULL,
    disabled INTEGER NOT NULL DEFAULT 0
);

CREATE TABLE session (
    token   TEXT    PRIMARY KEY,
    user_id INTEGER NOT NULL REFERENCES user (id) ON DELETE CASCADE,
    expires INTEGER NOT NULL
);

CREATE TABLE device_group (
    id   TEXT PRIMARY KEY,
    name TEXT NOT NULL UNIQUE
);

CREATE TABLE template (
    id     TEXT PRIMARY KEY,
    name   TEXT NOT NULL UNIQUE,
    config TEXT NOT NULL
);

-- Reserve global IDs in blocks. Deleting a device never rewinds a sequence.
CREATE TABLE sequence (
    name       TEXT    PRIMARY KEY,
    high_water INTEGER NOT NULL DEFAULT 0
);

INSERT INTO sequence (name) VALUES ('record'), ('task');
