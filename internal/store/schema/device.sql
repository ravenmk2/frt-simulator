-- Exactly one device per file. Group and template IDs refer to simulator.db.
CREATE TABLE device (
    id          TEXT    PRIMARY KEY NOT NULL,
    name        TEXT    NOT NULL,
    group_id    TEXT,
    template_id TEXT,
    config      TEXT    NOT NULL,
    enabled     INTEGER NOT NULL DEFAULT 0,
    persons     INTEGER NOT NULL DEFAULT 0,
    seq         INTEGER NOT NULL DEFAULT 0
);

CREATE UNIQUE INDEX device_singleton ON device ((1));

CREATE TABLE person (
    custom  TEXT    PRIMARY KEY NOT NULL,
    num     INTEGER NOT NULL UNIQUE,
    name    TEXT    NOT NULL,
    blob    TEXT    NOT NULL,
    updated INTEGER NOT NULL,
    data    TEXT    NOT NULL
);

CREATE INDEX person_photo ON person (blob) WHERE blob <> '';

CREATE TRIGGER add_person AFTER INSERT ON person
BEGIN
    UPDATE device
       SET persons = persons + 1,
           seq     = MAX(seq, NEW.num);
END;

CREATE TRIGGER del_person AFTER DELETE ON person
BEGIN
    UPDATE device SET persons = persons - 1;
END;

-- IDs are assigned globally. History and the delivery queue share a row.
CREATE TABLE record (
    id       INTEGER PRIMARY KEY,
    kind     TEXT    NOT NULL,
    custom   TEXT    NOT NULL,
    name     TEXT    NOT NULL,
    blob     TEXT    NOT NULL,
    stamp    INTEGER NOT NULL,
    state    TEXT    NOT NULL,
    attempts INTEGER NOT NULL DEFAULT 0,
    sent     INTEGER,
    latency  INTEGER NOT NULL DEFAULT 0,
    data     TEXT    NOT NULL
);

CREATE INDEX record_range   ON record (kind, stamp);
CREATE INDEX record_pending ON record (id)   WHERE state = 'pending';
CREATE INDEX record_photo   ON record (blob) WHERE blob <> '';

-- A task checkpoint and its record commit in the same transaction.
CREATE TABLE task (
    id   INTEGER PRIMARY KEY,
    data TEXT NOT NULL
);
