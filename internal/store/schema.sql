CREATE TABLE setting(key TEXT PRIMARY KEY, value TEXT NOT NULL) STRICT;

-- only what the program downloaded: the one source of what it may delete
CREATE TABLE file(
  path TEXT PRIMARY KEY, model_id TEXT NOT NULL, sha256 TEXT NOT NULL, size INTEGER NOT NULL, added_at TEXT NOT NULL) STRICT;

CREATE TABLE trial(
  id INTEGER PRIMARY KEY,
  state TEXT NOT NULL CHECK(state IN('running','paused','done','abandoned','failed')),
  need TEXT NOT NULL, ctx INTEGER NOT NULL, priority TEXT NOT NULL, shared INTEGER NOT NULL,
  formula TEXT NOT NULL CHECK(formula IN('express','full','night')), test_lang TEXT NOT NULL,
  bank_version TEXT NOT NULL, bank_print TEXT NOT NULL, list_date TEXT NOT NULL,
  machine TEXT NOT NULL,                             -- JSON of hardware.Machine
  budget_s INTEGER NOT NULL, spent_s REAL NOT NULL DEFAULT 0, -- time spent testing, downloads excluded
  created_at TEXT NOT NULL, ended_at TEXT, fault TEXT) STRICT;
CREATE UNIQUE INDEX one_open ON trial((1)) WHERE state IN('running','paused');

CREATE TABLE candidate(
  id INTEGER PRIMARY KEY, trial_id INTEGER NOT NULL REFERENCES trial ON DELETE CASCADE,
  model_id TEXT NOT NULL, rank INTEGER NOT NULL, offer TEXT NOT NULL, -- JSON of models.Offer, frozen
  paths TEXT, fault TEXT,                            -- JSON list once the files are there
  spare INTEGER NOT NULL DEFAULT 0,                  -- 1: tried only when those before it do not suit
  UNIQUE(trial_id, model_id)) STRICT;

CREATE TABLE config(
  id INTEGER PRIMARY KEY, candidate_id INTEGER NOT NULL REFERENCES candidate ON DELETE CASCADE,
  stage TEXT NOT NULL, key TEXT NOT NULL, body TEXT NOT NULL,         -- JSON of measure.Config
  loaded TEXT, fault TEXT,
  starts_open INTEGER NOT NULL DEFAULT 0,            -- counted before each start, back to 0 after a step: a PC that freezes is not tried forever
  UNIQUE(candidate_id, stage, key)) STRICT;

CREATE TABLE step(
  id INTEGER PRIMARY KEY, config_id INTEGER NOT NULL REFERENCES config ON DELETE CASCADE,
  stage TEXT NOT NULL, kind TEXT NOT NULL, item TEXT NOT NULL DEFAULT '', pass INTEGER NOT NULL DEFAULT 1,
  at TEXT NOT NULL, reading TEXT NOT NULL,           -- JSON of measure.Reading
  UNIQUE(config_id, stage, kind, item, pass)) STRICT;

CREATE TABLE comparison(
  id INTEGER PRIMARY KEY, trial_id INTEGER NOT NULL REFERENCES trial ON DELETE CASCADE,
  a INTEGER NOT NULL REFERENCES config ON DELETE CASCADE, b INTEGER NOT NULL REFERENCES config ON DELETE CASCADE,
  passes INTEGER NOT NULL, body TEXT NOT NULL, fault TEXT,            -- JSON of choice.Pair
  UNIQUE(a, b, passes)) STRICT;

CREATE TABLE answer(
  trial_id INTEGER PRIMARY KEY REFERENCES trial ON DELETE CASCADE,
  config_id INTEGER REFERENCES config, body TEXT NOT NULL, created_at TEXT NOT NULL) STRICT; -- JSON of api.Answer
