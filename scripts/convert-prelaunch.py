"""Create a baseline-compatible SQLite copy of a fully migrated pre-launch instance."""

import argparse
import os
import re
import sqlite3
import tempfile
from contextlib import closing
from pathlib import Path

BASELINE = Path(__file__).resolve().parents[1] / "apps/server/migrations/20261216000001_initial.sql"


def schema(db):
    # Ignore formatting introduced by ALTER TABLE, preserving quoted literals.
    return {
        name: re.findall(r"'(?:''|[^'])*'|\w+|[^\s]", sql)
        for name, sql in db.execute(
            "SELECT name,sql FROM sqlite_schema WHERE sql IS NOT NULL "
            "AND name NOT LIKE 'sqlite_%' AND name != 'goose_db_version'"
        )
    }


def convert(source, target):
    with closing(sqlite3.connect(":memory:")) as reference:
        reference.executescript(BASELINE.read_text().split("-- +goose Down")[0])
        expected = schema(reference)

    # Publish only a verified, closed database. A hard link cannot overwrite a file.
    with tempfile.TemporaryDirectory(dir=target.parent) as folder:
        copy = Path(folder) / "converted.db"
        copy.touch(mode=0o600)
        with closing(sqlite3.connect(copy)) as db:
            with closing(sqlite3.connect(source.resolve().as_uri() + "?mode=ro", uri=True)) as old:
                old.backup(db)
            db.execute("PRAGMA journal_mode=DELETE")
            versions = db.execute(
                "SELECT version_id FROM goose_db_version WHERE version_id>0 AND is_applied ORDER BY version_id"
            ).fetchall()
            if len(versions) != 26 or versions[0][0] != 20261205000000 or versions[-1][0] != 20261225000000:
                raise ValueError("Expected the final 26 pre-launch migrations")
            if schema(db) != expected:
                raise ValueError("Pre-launch schema differs from the release baseline")
            if db.execute("PRAGMA integrity_check").fetchall() != [("ok",)] or db.execute("PRAGMA foreign_key_check").fetchone():
                raise ValueError("SQLite integrity or foreign-key check failed")
            with db:
                db.execute("DELETE FROM goose_db_version WHERE version_id>0")
                db.execute("INSERT INTO goose_db_version(version_id,is_applied) VALUES(?,1)",
                           (int(BASELINE.name.split("_")[0]),))
        os.link(copy, target)


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("source", type=Path)
    parser.add_argument("destination", type=Path)
    args = parser.parse_args()
    convert(args.source, args.destination)
