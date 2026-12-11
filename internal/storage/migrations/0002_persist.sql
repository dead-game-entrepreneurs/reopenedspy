-- gstats persistent storage (OpenSpy persist_data, persist_keyed_data).
CREATE TABLE persist_data (
    profileid bigint NOT NULL,
    gameid integer NOT NULL,
    persist_type integer NOT NULL,
    data_index integer NOT NULL,
    data bytea NOT NULL,
    modified timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (profileid, gameid, persist_type, data_index)
);

CREATE TABLE persist_keyed_data (
    profileid bigint NOT NULL,
    gameid integer NOT NULL,
    persist_type integer NOT NULL,
    data_index integer NOT NULL,
    key_name text NOT NULL,
    key_value bytea NOT NULL,
    modified timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (profileid, gameid, persist_type, data_index, key_name)
);
