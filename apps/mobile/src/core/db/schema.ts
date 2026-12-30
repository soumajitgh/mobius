import {
  integer,
  primaryKey,
  real,
  sqliteTable,
  text,
} from "drizzle-orm/sqlite-core";

export const appSettings = sqliteTable("app_settings", {
  key: text("key").primaryKey().notNull(),
  value: text("value").notNull(),
  updatedAt: integer("updated_at").notNull(),
});

export const commandUsage = sqliteTable(
  "command_usage",
  {
    harnessKind: text("harness_kind").notNull(),
    projectId: text("project_id").notNull(),
    commandName: text("command_name").notNull(),
    count: integer("count").notNull().default(0),
    frecency: real("frecency").notNull().default(0),
    lastUsedAt: integer("last_used_at").notNull().default(0),
  },
  (table) => [
    primaryKey({
      columns: [table.harnessKind, table.projectId, table.commandName],
    }),
  ],
);

export type AppSettingRow = typeof appSettings.$inferSelect;
export type CommandUsageRow = typeof commandUsage.$inferSelect;
