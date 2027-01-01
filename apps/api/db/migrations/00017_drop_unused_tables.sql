-- +goose Up
-- The payment tables are left from Stripe, which the site no longer uses, and
-- only the local seed ever wrote system_settings.
--
-- Before this is released, a person exports stripe_payment, payment_grant and
-- user_account_link. Those rows are the record of money the club has taken.
--
-- No CASCADE, so anything unexpected that depends on one of these stops the
-- whole migration.

-- The only filter on audit_logs.severity is <> 'critical', which an index cannot
-- serve, and nothing filters the other two columns.
DROP INDEX "audit_severity_idx";
DROP INDEX "event_type_idx";
DROP INDEX "club_project_status_idx";

DROP TABLE "system_settings";
-- These go last: dropping their foreign keys locks "user", which every signed-in
-- request reads.
DROP TABLE "payment_grant";
DROP TABLE "user_account_link";
DROP TABLE "stripe_payment";

-- +goose Down
-- Brings back the empty structure. The rows are only in the export.
CREATE TABLE "stripe_payment" (
	"id" uuid PRIMARY KEY DEFAULT gen_random_uuid(),
	"stripe_session_id" text NOT NULL CONSTRAINT "stripe_payment_stripe_session_id_unique" UNIQUE,
	"stripe_customer_id" text,
	"stripe_payment_intent_id" text,
	"customer_email" text NOT NULL,
	"customer_name" text,
	"amount_total" integer,
	"currency" text DEFAULT 'usd',
	"payment_status" text NOT NULL,
	"linked_user_id" text,
	"linked_at" timestamp with time zone,
	"metadata" text,
	"created_at" timestamp with time zone DEFAULT now() NOT NULL,
	"updated_at" timestamp with time zone DEFAULT now() NOT NULL
);

CREATE TABLE "user_account_link" (
	"id" uuid PRIMARY KEY DEFAULT gen_random_uuid(),
	"user_id" text NOT NULL CONSTRAINT "unique_link_per_user" UNIQUE,
	"stripe_payment_id" uuid NOT NULL CONSTRAINT "unique_link_per_payment" UNIQUE,
	"provided_first_name" text NOT NULL,
	"provided_last_name" text NOT NULL,
	"provided_email" text NOT NULL,
	"is_verified" boolean DEFAULT true NOT NULL,
	"created_at" timestamp with time zone DEFAULT now() NOT NULL
);

CREATE TABLE "payment_grant" (
	"stripe_payment_id" uuid PRIMARY KEY REFERENCES "stripe_payment" ("id") ON DELETE CASCADE,
	"granted_at" timestamp with time zone DEFAULT now() NOT NULL
);

CREATE INDEX "stripe_payment_customer_email_idx" ON "stripe_payment" ("customer_email");
CREATE INDEX "stripe_payment_linked_user_id_idx" ON "stripe_payment" ("linked_user_id");
CREATE INDEX "stripe_payment_intent_id_idx" ON "stripe_payment" ("stripe_payment_intent_id");
ALTER TABLE "stripe_payment" ADD CONSTRAINT "stripe_payment_linked_user_id_user_id_fk" FOREIGN KEY ("linked_user_id") REFERENCES "user"("id") ON DELETE SET NULL;
ALTER TABLE "user_account_link" ADD CONSTRAINT "user_account_link_user_id_user_id_fk" FOREIGN KEY ("user_id") REFERENCES "user"("id") ON DELETE CASCADE;
ALTER TABLE "user_account_link" ADD CONSTRAINT "user_account_link_stripe_payment_id_stripe_payment_id_fk" FOREIGN KEY ("stripe_payment_id") REFERENCES "stripe_payment"("id") ON DELETE CASCADE;

CREATE TABLE "system_settings" (
	"id" text PRIMARY KEY DEFAULT 'default',
	"system_name" text DEFAULT 'DSGT Query Engine' NOT NULL,
	"maintenance_mode" boolean DEFAULT false NOT NULL,
	"require_email_verification" boolean DEFAULT true NOT NULL,
	"max_event_capacity" integer DEFAULT 500 NOT NULL,
	"allow_public_registration" boolean DEFAULT true NOT NULL,
	"updated_at" timestamp with time zone DEFAULT now() NOT NULL
);

CREATE INDEX "audit_severity_idx" ON "audit_logs" ("severity");
CREATE INDEX "event_type_idx" ON "hackathon_event" ("type");
CREATE INDEX "club_project_status_idx" ON "club_project" ("status");
