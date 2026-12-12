-- The gstats session challenge a snapshot was sent under, so processors can
-- check the per-player proofs games put in it (docs/services/gstats.md#game-snapshots).
-- Empty for snapshots stored before this column.
ALTER TABLE game_snapshots ADD COLUMN challenge text NOT NULL DEFAULT '';
