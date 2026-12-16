CREATE TABLE IF NOT EXISTS `app_settings` (
	`key` text PRIMARY KEY NOT NULL,
	`value` text NOT NULL,
	`updated_at` integer NOT NULL
);
--> statement-breakpoint
CREATE TABLE IF NOT EXISTS `command_usage` (
	`harness_kind` text NOT NULL,
	`project_id` text NOT NULL,
	`command_name` text NOT NULL,
	`count` integer DEFAULT 0 NOT NULL,
	`frecency` real DEFAULT 0 NOT NULL,
	`last_used_at` integer DEFAULT 0 NOT NULL,
	PRIMARY KEY(`harness_kind`, `project_id`, `command_name`)
);
