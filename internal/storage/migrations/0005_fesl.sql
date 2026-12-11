-- EA FESL entitlements granted per account (users.id) beyond a title's
-- built-in ones: game features sent at login, and object inventory items.
CREATE TABLE fesl_game_features (
    userid bigint NOT NULL,
    gameid integer NOT NULL,
    feature_id integer NOT NULL,
    status integer NOT NULL DEFAULT 0,
    expires_at timestamptz,
    -- NULL is upstream's -1 (no expiration).
    expiration_days integer,
    message text NOT NULL DEFAULT '',
    PRIMARY KEY (userid, gameid, feature_id)
);

CREATE TABLE fesl_object_inventory (
    userid bigint NOT NULL,
    gameid integer NOT NULL,
    entitle_id bigint NOT NULL,
    domain text NOT NULL,
    subdomain text NOT NULL,
    partition_key text NOT NULL,
    object_id text NOT NULL CHECK (object_id <> ''),
    edition_no integer NOT NULL DEFAULT 0,
    date_entitled timestamptz NOT NULL DEFAULT now(),
    use_count integer NOT NULL DEFAULT 0,
    PRIMARY KEY (userid, gameid, entitle_id)
);
CREATE INDEX fesl_object_inventory_lookup ON fesl_object_inventory (userid, gameid, domain, subdomain, partition_key);
