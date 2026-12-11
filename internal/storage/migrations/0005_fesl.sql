-- EA FESL entitlements (game features) and object inventory per account.
CREATE TABLE fesl_game_features (
    userid bigint NOT NULL,
    gameid integer NOT NULL,
    feature_id integer NOT NULL,
    status integer NOT NULL DEFAULT 0,
    expires_at timestamptz,
    message text NOT NULL DEFAULT '',
    PRIMARY KEY (userid, gameid, feature_id)
);

CREATE TABLE fesl_object_inventory (
    profileid bigint NOT NULL,
    gameid integer NOT NULL,
    object_id text NOT NULL,
    edition_no integer NOT NULL DEFAULT 0,
    date_entitled timestamptz NOT NULL DEFAULT now(),
    use_count integer NOT NULL DEFAULT 0,
    entitle_id integer NOT NULL DEFAULT 0,
    PRIMARY KEY (profileid, gameid, object_id)
);
