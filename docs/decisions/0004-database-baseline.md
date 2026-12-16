# Freeze the initial SQLite schema

The initial migration captures the final state of 26 pre-launch migrations. It creates 15 application tables, 13 explicit indexes, a task completion trigger and the singleton instance record. The baseline rollback deliberately fails to protect account data. Add future changes as new Goose versions. See the [offline conversion procedure](../../server/migrations/README.md#pre-launch-databases).
