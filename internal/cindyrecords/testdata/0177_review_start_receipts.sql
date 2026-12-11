-- Cindy v0.1.172 (Apache-2.0), apps/desktop/drizzle/0177_review_start_receipts.sql
-- and the db.exec body from scripts/0177_review_start_receipts.ts.
CREATE TABLE `review_start_receipts` (
	`source_session_id` text NOT NULL,
	`operation_id` text NOT NULL,
	`child_id` text NOT NULL,
	`card_id` text NOT NULL,
	`owner_scope` text NOT NULL,
	`original_token` text NOT NULL,
	`holder_token` text,
	`phase` text NOT NULL,
	`revision` integer NOT NULL,
	`created_at` integer NOT NULL,
	`publish_basis` text,
	`outcome` text,
	PRIMARY KEY(`source_session_id`, `operation_id`),
	FOREIGN KEY (`source_session_id`) REFERENCES `sessions`(`id`) ON UPDATE no action ON DELETE cascade,
	CONSTRAINT "review_start_basis_envelope" CHECK("review_start_receipts"."publish_basis" IS NULL OR (
    length(CAST("review_start_receipts"."publish_basis" AS BLOB)) <= 1048576 AND json_valid("review_start_receipts"."publish_basis")
    AND json_type("review_start_receipts"."publish_basis", '$.version') IS 'integer' AND json_extract("review_start_receipts"."publish_basis", '$.version') > 0)),
	CONSTRAINT "review_start_outcome_envelope" CHECK("review_start_receipts"."outcome" IS NULL OR (
    length(CAST("review_start_receipts"."outcome" AS BLOB)) <= 1048576 AND json_valid("review_start_receipts"."outcome")
    AND json_type("review_start_receipts"."outcome", '$.version') IS 'integer' AND json_extract("review_start_receipts"."outcome", '$.version') > 0))
);
--> statement-breakpoint
CREATE UNIQUE INDEX `uniq_review_start_receipts_child` ON `review_start_receipts` (`child_id`);
CREATE TRIGGER review_start_receipts_delete_source AFTER UPDATE OF status ON sessions
    WHEN NEW.status = 'deleted'
    BEGIN
      DELETE FROM review_start_receipts WHERE source_session_id = NEW.id;
    END;
    CREATE TRIGGER review_start_receipts_clear_history AFTER UPDATE OF cleared_at ON sessions
    WHEN NEW.cleared_at IS NOT NULL AND (OLD.cleared_at IS NULL OR NEW.cleared_at > OLD.cleared_at)
    BEGIN
      DELETE FROM messages WHERE session_id = NEW.id AND client_id = 'review:source-lease:v1'
        AND content IN (SELECT original_token FROM review_start_receipts
          WHERE source_session_id = NEW.id AND phase = 'reserved' AND created_at <= NEW.cleared_at);
      DELETE FROM review_start_receipts WHERE source_session_id = NEW.id AND created_at <= NEW.cleared_at;
    END;
