-- GameSpy web services (docs/services/web.md): SAKE storage, ATLAS
-- competition, gstats player progress and leaderboards, GameSpy Arcade
-- content. Ported from OpenSpy's MongoDB collections and MOTDWeb MySQL.

-- One row per SAKE table that ever held a record; it allocates record IDs.
CREATE TABLE sake_tables (
    gameid integer NOT NULL,
    table_id text NOT NULL,
    last_record_id bigint NOT NULL DEFAULT 0,
    PRIMARY KEY (gameid, table_id)
);

CREATE TABLE sake_records (
    gameid integer NOT NULL,
    table_id text NOT NULL,
    record_id bigint NOT NULL,
    owner_id bigint NOT NULL,
    fields jsonb NOT NULL DEFAULT '{}',
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (gameid, table_id, record_id),
    FOREIGN KEY (gameid, table_id) REFERENCES sake_tables (gameid, table_id)
);
CREATE INDEX sake_records_owner ON sake_records (gameid, table_id, owner_id);

CREATE TABLE sake_ratings (
    gameid integer NOT NULL,
    table_id text NOT NULL,
    record_id bigint NOT NULL,
    rater_id bigint NOT NULL,
    rating integer NOT NULL,
    PRIMARY KEY (gameid, table_id, record_id, rater_id),
    FOREIGN KEY (gameid, table_id, record_id) REFERENCES sake_records (gameid, table_id, record_id) ON DELETE CASCADE
);

CREATE TABLE sake_file_counters (
    gameid integer PRIMARY KEY,
    last_file_id bigint NOT NULL DEFAULT 0
);

CREATE TABLE sake_files (
    gameid integer NOT NULL,
    file_id bigint NOT NULL,
    owner_id bigint NOT NULL,
    name text NOT NULL,
    data bytea NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (gameid, file_id),
    UNIQUE (gameid, owner_id, name)
);

-- ATLAS competition sessions, report intentions and submitted reports.
CREATE TABLE competition_sessions (
    csid text PRIMARY KEY,
    gameid integer NOT NULL,
    profileid bigint NOT NULL,
    platformid integer,
    matchless boolean NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE competition_intentions (
    ccid text PRIMARY KEY,
    csid text NOT NULL,
    gameid integer NOT NULL,
    profileid bigint NOT NULL,
    authoritative integer NOT NULL,
    modified timestamptz NOT NULL DEFAULT now(),
    UNIQUE (gameid, profileid, csid)
);

CREATE TABLE competition_reports (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    csid text NOT NULL REFERENCES competition_sessions (csid) ON DELETE CASCADE,
    ccid text NOT NULL,
    profileid bigint NOT NULL,
    gameid integer NOT NULL,
    authoritative integer NOT NULL,
    report jsonb NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX competition_reports_csid ON competition_reports (csid);

-- Stats pages per player and leaderboard documents per game. json (not
-- jsonb) keeps key order, which the stats sites print as columns.
CREATE TABLE player_progress (
    gameid integer NOT NULL,
    profileid bigint NOT NULL,
    page_key text NOT NULL,
    data json NOT NULL,
    modified timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (gameid, profileid, page_key)
);
CREATE INDEX player_progress_page ON player_progress (gameid, page_key);

CREATE TABLE leaderboards (
    gameid integer NOT NULL,
    base_key text NOT NULL,
    data json NOT NULL,
    modified timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (gameid, base_key)
);

-- GameSpy Arcade software catalog (MOTDWeb services, files, detection,
-- visibleservices) and user portraits and files.
CREATE TABLE gsa_services (
    id integer PRIMARY KEY,
    name text NOT NULL,
    keys text NOT NULL,
    modified timestamptz NOT NULL DEFAULT now(),
    active boolean NOT NULL DEFAULT true
);

CREATE TABLE gsa_files (
    id integer PRIMARY KEY,
    service_id integer NOT NULL,
    name text NOT NULL,
    fsvid integer NOT NULL,
    num1 integer NOT NULL,
    num2 integer NOT NULL,
    modified timestamptz NOT NULL DEFAULT now(),
    active boolean NOT NULL DEFAULT true
);

CREATE TABLE gsa_detection (
    id integer PRIMARY KEY,
    service_id integer NOT NULL,
    keys text NOT NULL,
    modified timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE gsa_visible_services (
    service_id integer NOT NULL,
    product_id integer NOT NULL,
    PRIMARY KEY (service_id, product_id)
);

CREATE TABLE gsa_user_images (
    profileid bigint NOT NULL,
    picnum integer NOT NULL,
    chaticon boolean NOT NULL,
    fake_path text NOT NULL,
    data bytea NOT NULL,
    PRIMARY KEY (profileid, picnum, chaticon)
);
CREATE INDEX gsa_user_images_path ON gsa_user_images (fake_path, chaticon);

CREATE TABLE gsa_user_files (
    profileid bigint NOT NULL,
    filename text NOT NULL,
    fake_path text NOT NULL,
    data bytea NOT NULL,
    PRIMARY KEY (profileid, filename)
);
CREATE INDEX gsa_user_files_path ON gsa_user_files (fake_path);
