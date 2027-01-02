# Freeze the initial SQLite schema

The initial migration captures the consolidated pre-launch schema. It creates 17 application tables, 18 explicit indexes, a task completion trigger and the singleton instance record. The baseline rollback deliberately fails to protect account data. Add future changes as new Goose versions. See the [offline conversion procedure](../../apps/server/migrations/README.md#pre-launch-databases).
