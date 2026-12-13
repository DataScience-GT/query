-- +goose Up
--
-- The Drizzle schema as `drizzle-kit export --sql` printed it, run in packages/db
-- with a throwaway DATABASE_URL:
--
--   DATABASE_URL=postgres://u:p@localhost:5432/x drizzle-kit export --sql > out.sql
--
-- Everything below the blank line is that output with one edit: the constraint
-- names are production's. The older `drizzle-kit push` that built production
-- named them `_fk`, `_unique` and `_pk`, where export prints `_fkey`, `_key` and
-- `_pkey`, and nine inline UNIQUEs got explicit names to match. A database that
-- `drizzle-kit push` built already has all of it: `queryctl migrate adopt` checks
-- that and records this migration as applied without running it.

CREATE TYPE "security_severity" AS ENUM('info', 'warn', 'critical');
CREATE TABLE "account" (
	"userId" text NOT NULL,
	"type" text NOT NULL,
	"provider" text,
	"providerAccountId" text,
	"refresh_token" text,
	"access_token" text,
	"expires_at" integer,
	"token_type" text,
	"scope" text,
	"id_token" text,
	"session_state" text,
	CONSTRAINT "account_provider_providerAccountId_pk" PRIMARY KEY("provider","providerAccountId")
);

CREATE TABLE "auth_code_throttle" (
	"identifier" text PRIMARY KEY,
	"issue_window_start" timestamp with time zone DEFAULT now() NOT NULL,
	"codes_issued" integer DEFAULT 0 NOT NULL,
	"failure_window_start" timestamp with time zone DEFAULT now() NOT NULL,
	"failures" integer DEFAULT 0 NOT NULL,
	"lockouts" integer DEFAULT 0 NOT NULL,
	"locked_until" timestamp with time zone
);

CREATE TABLE "session" (
	"sessionToken" text PRIMARY KEY,
	"userId" text NOT NULL,
	"expires" timestamp with time zone NOT NULL
);

CREATE TABLE "user" (
	"id" text PRIMARY KEY,
	"name" text,
	"email" text NOT NULL,
	"emailVerified" timestamp with time zone,
	"image" text
);

CREATE TABLE "verificationToken" (
	"identifier" text,
	"token" text,
	"expires" timestamp with time zone NOT NULL,
	"attempts" integer DEFAULT 0 NOT NULL,
	CONSTRAINT "verificationToken_identifier_token_pk" PRIMARY KEY("identifier","token")
);

CREATE TABLE "member" (
	"id" uuid PRIMARY KEY DEFAULT gen_random_uuid(),
	"user_id" text NOT NULL CONSTRAINT "unique_member_per_user" UNIQUE,
	"member_type" text DEFAULT 'new' NOT NULL,
	"pass_code" uuid DEFAULT gen_random_uuid() NOT NULL CONSTRAINT "member_pass_code_unique" UNIQUE,
	"first_name" text NOT NULL,
	"last_name" text NOT NULL,
	"phone_number" text,
	"school" text,
	"major" text,
	"graduation_year" integer,
	"is_active" boolean DEFAULT true NOT NULL,
	"bootcamp_member" boolean DEFAULT false NOT NULL,
	"bootcamp_term" text,
	"joined_at" timestamp with time zone DEFAULT now() NOT NULL,
	"membership_start_date" timestamp with time zone NOT NULL,
	"membership_end_date" timestamp with time zone,
	"renewal_count" integer DEFAULT 0 NOT NULL,
	"skills" text[],
	"interests" text[],
	"linkedin_url" text,
	"github_url" text,
	"portfolio_url" text,
	"created_at" timestamp with time zone DEFAULT now() NOT NULL,
	"updated_at" timestamp with time zone DEFAULT now() NOT NULL
);

CREATE TABLE "membership_history" (
	"id" uuid PRIMARY KEY DEFAULT gen_random_uuid(),
	"member_id" uuid NOT NULL,
	"action" text NOT NULL,
	"start_date" timestamp with time zone NOT NULL,
	"end_date" timestamp with time zone,
	"notes" text,
	"created_at" timestamp with time zone DEFAULT now() NOT NULL
);

CREATE TABLE "user_profile" (
	"id" uuid PRIMARY KEY DEFAULT gen_random_uuid(),
	"user_id" text NOT NULL CONSTRAINT "user_profile_user_id_unique" UNIQUE,
	"bio" text,
	"website" text,
	"location" text,
	"gt_email" text CONSTRAINT "user_profile_gt_email_unique" UNIQUE,
	"created_at" timestamp with time zone DEFAULT now() NOT NULL,
	"updated_at" timestamp with time zone DEFAULT now() NOT NULL
);

CREATE TABLE "member_resume" (
	"id" uuid PRIMARY KEY DEFAULT gen_random_uuid(),
	"user_id" text NOT NULL CONSTRAINT "member_resume_user_id_unique" UNIQUE,
	"storage_key" text NOT NULL,
	"file_name" text NOT NULL,
	"size_bytes" integer NOT NULL,
	"uploaded_at" timestamp with time zone DEFAULT now() NOT NULL
);

CREATE TABLE "discord_link" (
	"id" uuid PRIMARY KEY DEFAULT gen_random_uuid(),
	"user_id" text NOT NULL,
	"discord_user_id" text NOT NULL,
	"discord_username" text NOT NULL,
	"linked_at" timestamp with time zone DEFAULT now() NOT NULL,
	"access_token_enc" text,
	"refresh_token_enc" text,
	"token_expires_at" timestamp with time zone,
	"roles_sig" text,
	"sync_attempted_at" timestamp with time zone
);

CREATE TABLE "hackathon_announcement_recipient" (
	"id" uuid PRIMARY KEY DEFAULT gen_random_uuid(),
	"announcement_id" uuid NOT NULL,
	"user_id" text NOT NULL,
	"email" text NOT NULL,
	"claimed_at" timestamp with time zone,
	"sent_at" timestamp with time zone,
	"failed_at" timestamp with time zone
);

CREATE TABLE "hackathon_announcement" (
	"id" uuid PRIMARY KEY DEFAULT gen_random_uuid(),
	"hackathon_id" uuid NOT NULL,
	"audience" text NOT NULL,
	"subject" text NOT NULL,
	"heading" text NOT NULL,
	"body" text NOT NULL,
	"cta_label" text,
	"cta_url" text,
	"created_by_id" text,
	"created_at" timestamp with time zone DEFAULT now() NOT NULL
);

CREATE TABLE "hackathon_application_draft" (
	"id" uuid PRIMARY KEY DEFAULT gen_random_uuid(),
	"user_id" text NOT NULL,
	"hackathon_id" uuid NOT NULL,
	"data" jsonb NOT NULL,
	"created_at" timestamp with time zone DEFAULT now() NOT NULL,
	"updated_at" timestamp with time zone DEFAULT now() NOT NULL,
	"reminder_sent_at" timestamp with time zone
);

CREATE TABLE "hackathon_ban" (
	"id" uuid PRIMARY KEY DEFAULT gen_random_uuid(),
	"email" text NOT NULL,
	"reason" text NOT NULL,
	"banned_by" text,
	"created_at" timestamp with time zone DEFAULT now() NOT NULL
);

CREATE TABLE "hackathon_check_in_flag" (
	"id" uuid PRIMARY KEY DEFAULT gen_random_uuid(),
	"hackathon_id" uuid NOT NULL,
	"participant_id" uuid NOT NULL,
	"event_id" uuid,
	"conflict_event_id" uuid,
	"rule" text NOT NULL,
	"method" text NOT NULL,
	"attempted_by_id" text,
	"attempts" integer DEFAULT 1 NOT NULL,
	"created_at" timestamp with time zone DEFAULT now() NOT NULL,
	"last_attempt_at" timestamp with time zone DEFAULT now() NOT NULL,
	"dismissed_at" timestamp with time zone,
	"dismissed_by_id" text
);

CREATE TABLE "hackathon_event_attendee" (
	"id" uuid PRIMARY KEY DEFAULT gen_random_uuid(),
	"event_id" uuid NOT NULL,
	"participant_id" uuid NOT NULL,
	"checked_in_at" timestamp with time zone DEFAULT now() NOT NULL,
	"points_awarded" integer,
	"method" text,
	"checked_in_by_id" text
);

CREATE TABLE "hackathon_event" (
	"id" uuid PRIMARY KEY DEFAULT gen_random_uuid(),
	"hackathon_id" uuid NOT NULL,
	"name" text NOT NULL,
	"description" text,
	"type" text NOT NULL,
	"location" text NOT NULL,
	"start_time" timestamp with time zone NOT NULL,
	"end_time" timestamp with time zone NOT NULL,
	"points" integer DEFAULT 0 NOT NULL,
	"check_in_code" text,
	"self_check_in" boolean DEFAULT false NOT NULL,
	"created_at" timestamp with time zone DEFAULT now() NOT NULL,
	"updated_at" timestamp with time zone DEFAULT now() NOT NULL,
	CONSTRAINT "hackathon_event_times_check" CHECK ("end_time" >= "start_time"),
	CONSTRAINT "hackathon_event_points_check" CHECK ("points" >= 0)
);

CREATE TABLE "hackathon_interest" (
	"id" uuid PRIMARY KEY DEFAULT gen_random_uuid(),
	"hackathon_id" uuid NOT NULL,
	"user_id" text NOT NULL,
	"school" text,
	"country" text,
	"graduation_year" integer,
	"experience" text,
	"registration_open_email_sent_at" timestamp with time zone,
	"registration_open_email_claimed_at" timestamp with time zone,
	"registration_open_email_failed_at" timestamp with time zone,
	"created_at" timestamp with time zone DEFAULT now() NOT NULL,
	"updated_at" timestamp with time zone DEFAULT now() NOT NULL
);

CREATE TABLE "hackathon_participant" (
	"id" uuid PRIMARY KEY DEFAULT gen_random_uuid(),
	"hackathon_id" uuid NOT NULL,
	"user_id" text NOT NULL,
	"member_id" uuid,
	"registration_status" text DEFAULT 'pending' NOT NULL,
	"team_id" uuid,
	"first_name" text,
	"last_name" text,
	"phone" text,
	"age" integer,
	"gender" text,
	"pronouns" text,
	"race" text,
	"underrepresented" boolean DEFAULT false,
	"school" text,
	"major" text,
	"first_generation" boolean DEFAULT false,
	"graduation_year" integer,
	"level_of_study" text,
	"country" text,
	"hackathons_attended" integer,
	"resume_url" text,
	"linkedin_url" text,
	"github_url" text,
	"why_attend" text,
	"shirt_size" text,
	"dietary_restrictions" text[],
	"emergency_contact" text,
	"emergency_phone" text,
	"needs_hardware" boolean DEFAULT false,
	"is_gt_student" boolean,
	"is_dsgt_member" boolean,
	"attended_hacklytics_before" boolean,
	"us_citizen" text,
	"travel_reimbursement" boolean,
	"travel_from_city" text,
	"travel_from_state" text,
	"travel_from_country" text,
	"travel_distance" text,
	"travel_method" text,
	"tech_journey" text,
	"helpful_feedback" text,
	"track_interest" text,
	"dream_build" text,
	"referral_source" text,
	"ramadan_fasting" text,
	"anything_else" text,
	"favorite_flower" text,
	"favorite_snack" text,
	"excitement" integer,
	"agree_to_code_of_conduct" boolean DEFAULT false,
	"mlh_code_of_conduct" boolean DEFAULT false,
	"mlh_data_sharing" boolean DEFAULT false,
	"mlh_informational_emails" boolean DEFAULT false,
	"checked_in_at" timestamp with time zone,
	"attendance_confirmed_at" timestamp with time zone,
	"has_submitted_project" boolean DEFAULT false NOT NULL,
	"acceptance_email_sent_at" timestamp with time zone,
	"acceptance_wave" integer,
	"discord_user_id" text,
	"discord_username" text,
	"discord_linked_at" timestamp with time zone,
	"food_group" text,
	"ramadan_role_opt_in" boolean,
	"registered_at" timestamp with time zone DEFAULT now() NOT NULL,
	"updated_at" timestamp with time zone DEFAULT now() NOT NULL
);

CREATE TABLE "hackathon_project" (
	"id" uuid PRIMARY KEY DEFAULT gen_random_uuid(),
	"hackathon_id" uuid NOT NULL,
	"team_id" uuid,
	"submitted_by_id" uuid,
	"name" text NOT NULL,
	"description" text NOT NULL,
	"technologies" text[],
	"tracks" text[],
	"challenges" text[],
	"is_create_x" boolean DEFAULT false,
	"team_members" text[],
	"github_url" text,
	"demo_url" text,
	"video_url" text,
	"slides" text,
	"status" text DEFAULT 'draft' NOT NULL,
	"score" integer,
	"ranking" integer,
	"submitted_at" timestamp with time zone,
	"withdrawn_by_admin_at" timestamp with time zone,
	"created_at" timestamp with time zone DEFAULT now() NOT NULL,
	"updated_at" timestamp with time zone DEFAULT now() NOT NULL
);

CREATE TABLE "hackathon_team" (
	"id" uuid PRIMARY KEY DEFAULT gen_random_uuid(),
	"hackathon_id" uuid NOT NULL,
	"name" text NOT NULL,
	"description" text,
	"max_members" integer DEFAULT 4 NOT NULL,
	"captain_id" text NOT NULL,
	"is_open" boolean DEFAULT true NOT NULL,
	"created_at" timestamp with time zone DEFAULT now() NOT NULL,
	"updated_at" timestamp with time zone DEFAULT now() NOT NULL,
	CONSTRAINT "team_max_members_check" CHECK ("max_members" > 0)
);

CREATE TABLE "hackathon" (
	"id" uuid PRIMARY KEY DEFAULT gen_random_uuid(),
	"name" text NOT NULL CONSTRAINT "unique_hackathon_name" UNIQUE,
	"description" text,
	"location" text,
	"start_date" timestamp with time zone NOT NULL,
	"end_date" timestamp with time zone NOT NULL,
	"registration_deadline" timestamp with time zone,
	"hacking_start_time" timestamp with time zone,
	"max_participants" integer,
	"status" text DEFAULT 'draft' NOT NULL,
	"prizes" json,
	"rules" text,
	"theme" text,
	"tracks" text[],
	"challenges" text[],
	"website_url" text,
	"is_public" boolean DEFAULT true NOT NULL,
	"judging_active" boolean DEFAULT false NOT NULL,
	"store_catalog_visible" boolean DEFAULT false NOT NULL,
	"store_open" boolean DEFAULT false NOT NULL,
	"store_location" text,
	"created_at" timestamp with time zone DEFAULT now() NOT NULL,
	"updated_at" timestamp with time zone DEFAULT now() NOT NULL,
	CONSTRAINT "hackathon_dates_check" CHECK ("end_date" >= "start_date"),
	CONSTRAINT "hackathon_max_participants_check" CHECK ("max_participants" > 0)
);

CREATE TABLE "admin" (
	"id" uuid PRIMARY KEY DEFAULT gen_random_uuid(),
	"user_id" text NOT NULL CONSTRAINT "admin_user_id_unique" UNIQUE,
	"role" text DEFAULT 'admin' NOT NULL,
	"permissions" text[],
	"is_active" boolean DEFAULT true NOT NULL,
	"expires_at" timestamp with time zone,
	"created_at" timestamp with time zone DEFAULT now() NOT NULL,
	"updated_at" timestamp with time zone DEFAULT now() NOT NULL
);

CREATE TABLE "event_check_in" (
	"id" uuid PRIMARY KEY DEFAULT gen_random_uuid(),
	"event_id" uuid NOT NULL,
	"user_id" text NOT NULL,
	"member_id" uuid,
	"check_in_method" text DEFAULT 'qr_code' NOT NULL,
	"checked_in_at" timestamp with time zone DEFAULT now() NOT NULL
);

CREATE TABLE "event" (
	"id" uuid PRIMARY KEY DEFAULT gen_random_uuid(),
	"title" text NOT NULL,
	"description" text,
	"location" text,
	"event_date" timestamp with time zone NOT NULL,
	"qr_code" text NOT NULL CONSTRAINT "event_qr_code_unique" UNIQUE,
	"check_in_enabled" boolean DEFAULT true NOT NULL,
	"bootcamp_week" integer,
	"bootcamp_term" text,
	"bootcamp_only" boolean DEFAULT false NOT NULL,
	"kind" text GENERATED ALWAYS AS (case when bootcamp_term is null then 'club' else 'bootcamp' end) STORED,
	"max_check_ins" integer,
	"created_by_id" text NOT NULL,
	"created_at" timestamp with time zone DEFAULT now() NOT NULL,
	"updated_at" timestamp with time zone DEFAULT now() NOT NULL,
	CONSTRAINT "event_max_check_ins_check" CHECK ("max_check_ins" > 0)
);

CREATE TABLE "bootcamp_workshop" (
	"id" uuid PRIMARY KEY DEFAULT gen_random_uuid(),
	"term" text NOT NULL,
	"week" integer NOT NULL,
	"title" text NOT NULL,
	"materials_key" text,
	"materials_file_name" text,
	"materials_size_bytes" integer,
	"solution_key" text,
	"solution_file_name" text,
	"solution_size_bytes" integer,
	"recording_url" text,
	"is_published" boolean DEFAULT false NOT NULL,
	"created_at" timestamp with time zone DEFAULT now() NOT NULL,
	"updated_at" timestamp with time zone DEFAULT now() NOT NULL
);

CREATE TABLE "hackathon_result" (
	"id" uuid PRIMARY KEY DEFAULT gen_random_uuid(),
	"hackathon_id" uuid NOT NULL,
	"project_id" uuid NOT NULL,
	"source_project_id" uuid,
	"track" text DEFAULT 'overall' NOT NULL,
	"placement" integer NOT NULL,
	"weighted_score" numeric(6,2),
	"vote_count" integer DEFAULT 0 NOT NULL,
	"published_at" timestamp with time zone,
	"computed_at" timestamp with time zone DEFAULT now() NOT NULL
);

CREATE TABLE "judge_assignment" (
	"id" uuid PRIMARY KEY DEFAULT gen_random_uuid(),
	"judge_id" uuid NOT NULL,
	"hackathon_id" uuid NOT NULL,
	"assigned_at" timestamp with time zone DEFAULT now() NOT NULL,
	"status" text DEFAULT 'pending' NOT NULL,
	"is_lead" boolean DEFAULT false NOT NULL,
	"track" text
);

CREATE TABLE "judge_interest" (
	"id" uuid PRIMARY KEY DEFAULT gen_random_uuid(),
	"edition" text NOT NULL,
	"name" text NOT NULL,
	"email" text NOT NULL,
	"company" text NOT NULL,
	"title" text,
	"expertise" text,
	"linkedin_url" text,
	"message" text,
	"created_at" timestamp with time zone DEFAULT now() NOT NULL,
	"updated_at" timestamp with time zone DEFAULT now() NOT NULL
);

CREATE TABLE "judge_vote" (
	"id" uuid PRIMARY KEY DEFAULT gen_random_uuid(),
	"judge_id" uuid NOT NULL,
	"project_id" uuid NOT NULL,
	"score" integer NOT NULL,
	"score_creativity" integer,
	"score_impact" integer,
	"score_scope" integer,
	"score_clarity" integer,
	"score_soundness" integer,
	"comment" text,
	"duration_seconds" integer,
	"voted_at" timestamp with time zone DEFAULT now() NOT NULL,
	"updated_at" timestamp with time zone DEFAULT now() NOT NULL
);

CREATE TABLE "judge" (
	"id" uuid PRIMARY KEY DEFAULT gen_random_uuid(),
	"user_id" text NOT NULL,
	"hackathon_id" uuid NOT NULL,
	"name" text,
	"email" text,
	"phone" text,
	"company" text,
	"title" text,
	"specialty" text,
	"linkedin_url" text,
	"github_url" text,
	"previous_experience" text,
	"dietary_restrictions" text[],
	"shirt_size" text,
	"can_attend_in_person" boolean,
	"why_judge" text,
	"is_active" boolean DEFAULT false NOT NULL,
	"checked_in_at" timestamp with time zone,
	"checked_in_by_id" text,
	"created_at" timestamp with time zone DEFAULT now() NOT NULL,
	"updated_at" timestamp with time zone DEFAULT now() NOT NULL
);

CREATE TABLE "judging_project" (
	"id" uuid PRIMARY KEY DEFAULT gen_random_uuid(),
	"hackathon_id" uuid NOT NULL,
	"source_project_id" uuid,
	"qr_code" uuid DEFAULT gen_random_uuid() NOT NULL CONSTRAINT "judging_project_qr_code_unique" UNIQUE,
	"name" text NOT NULL,
	"description" text,
	"table_number" integer NOT NULL,
	"zone" text,
	"category" text,
	"team_members" text,
	"project_url" text,
	"repo_url" text,
	"tracks" text[],
	"challenges" text[],
	"is_create_x" boolean DEFAULT false,
	"withdrawn_at" timestamp with time zone,
	"created_at" timestamp with time zone DEFAULT now() NOT NULL
);

CREATE TABLE "judging_announcement" (
	"id" uuid PRIMARY KEY DEFAULT gen_random_uuid(),
	"hackathon_id" uuid NOT NULL,
	"room_id" uuid,
	"message" text NOT NULL,
	"include_guests" boolean DEFAULT true NOT NULL,
	"is_urgent" boolean DEFAULT false NOT NULL,
	"created_by_id" text,
	"created_at" timestamp with time zone DEFAULT now() NOT NULL,
	"cleared_at" timestamp with time zone
);

CREATE TABLE "judging_appointment" (
	"id" uuid PRIMARY KEY DEFAULT gen_random_uuid(),
	"schedule_id" uuid NOT NULL,
	"hackathon_id" uuid NOT NULL,
	"entry_id" uuid NOT NULL,
	"challenge_id" uuid NOT NULL,
	"room_id" uuid NOT NULL,
	"starts_at" timestamp with time zone NOT NULL,
	"deadline_at" timestamp with time zone NOT NULL,
	"ends_at" timestamp with time zone NOT NULL,
	"revision" integer DEFAULT 0 NOT NULL,
	"assigned_judge_id" uuid,
	CONSTRAINT "judging_appointment_times_check" CHECK ("starts_at" <= "deadline_at" and "deadline_at" <= "ends_at")
);

CREATE TABLE "judging_building" (
	"id" uuid PRIMARY KEY DEFAULT gen_random_uuid(),
	"hackathon_id" uuid NOT NULL,
	"name" text NOT NULL,
	"created_at" timestamp with time zone DEFAULT now() NOT NULL
);

CREATE TABLE "judging_challenge" (
	"id" uuid PRIMARY KEY DEFAULT gen_random_uuid(),
	"hackathon_id" uuid NOT NULL,
	"label" text NOT NULL,
	"parent_id" uuid,
	"is_group" boolean DEFAULT false NOT NULL,
	"import_label_match" text,
	"is_general" boolean DEFAULT false NOT NULL,
	"mode" text DEFAULT 'scheduled' NOT NULL,
	"display_order" integer DEFAULT 0 NOT NULL,
	"created_at" timestamp with time zone DEFAULT now() NOT NULL
);

CREATE TABLE "judging_claim_link" (
	"id" uuid PRIMARY KEY DEFAULT gen_random_uuid(),
	"member_id" uuid NOT NULL,
	"hackathon_id" uuid NOT NULL,
	"token" text,
	"sent_at" timestamp with time zone,
	"expires_at" timestamp with time zone NOT NULL,
	"consumed_at" timestamp with time zone,
	"consumed_by_id" text,
	"created_at" timestamp with time zone DEFAULT now() NOT NULL
);

CREATE TABLE "judging_config" (
	"hackathon_id" uuid PRIMARY KEY,
	"state" text DEFAULT 'draft' NOT NULL,
	"opened_at" timestamp with time zone,
	"closed_at" timestamp with time zone,
	"show_all_scores" boolean DEFAULT false NOT NULL,
	"inventory_locked_at" timestamp with time zone,
	"inventory_locked_by_id" text,
	"groups_initialized_at" timestamp with time zone,
	"itinerary_published" boolean DEFAULT false NOT NULL,
	"emergency_mode" boolean DEFAULT false NOT NULL,
	"claims_started_at" timestamp with time zone,
	"auto_rebalance" boolean DEFAULT true NOT NULL,
	"repo_check_enabled" boolean DEFAULT false NOT NULL,
	"repo_check_grace_minutes" integer DEFAULT 0 NOT NULL,
	"repo_check_last_run_at" timestamp with time zone,
	"created_at" timestamp with time zone DEFAULT now() NOT NULL,
	"updated_at" timestamp with time zone DEFAULT now() NOT NULL
);

CREATE TABLE "judging_deliberation_entry" (
	"id" uuid PRIMARY KEY DEFAULT gen_random_uuid(),
	"section_id" uuid NOT NULL,
	"entry_id" uuid NOT NULL,
	"note" text DEFAULT '' NOT NULL,
	"display_order" integer DEFAULT 0 NOT NULL
);

CREATE TABLE "judging_deliberation_section" (
	"id" uuid PRIMARY KEY DEFAULT gen_random_uuid(),
	"judge_id" uuid NOT NULL,
	"title" text NOT NULL,
	"display_order" integer DEFAULT 0 NOT NULL,
	"created_at" timestamp with time zone DEFAULT now() NOT NULL
);

CREATE TABLE "judging_entry" (
	"id" uuid PRIMARY KEY DEFAULT gen_random_uuid(),
	"hackathon_id" uuid NOT NULL,
	"source" text NOT NULL,
	"source_project_id" uuid,
	"title" text NOT NULL,
	"submission_url" text,
	"description" text DEFAULT '' NOT NULL,
	"demo_links" text[] NOT NULL,
	"video_url" text,
	"technologies" text[] NOT NULL,
	"universities" text[] NOT NULL,
	"prize_categories" text[] NOT NULL,
	"participant_count" integer DEFAULT 1 NOT NULL,
	"project_created_at" timestamp with time zone,
	"submitted_at" timestamp with time zone,
	"deleted_at" timestamp with time zone,
	"deleted_by_id" text,
	"prize_ineligible_at" timestamp with time zone,
	"prize_ineligible_by_id" text,
	"created_at" timestamp with time zone DEFAULT now() NOT NULL,
	"updated_at" timestamp with time zone DEFAULT now() NOT NULL
);

CREATE TABLE "judging_entry_challenge" (
	"entry_id" uuid,
	"challenge_id" uuid,
	"hackathon_id" uuid NOT NULL,
	"is_opt_in" boolean DEFAULT true NOT NULL,
	CONSTRAINT "judging_entry_challenge_entry_id_challenge_id_pk" PRIMARY KEY("entry_id","challenge_id")
);

CREATE TABLE "judging_entry_member" (
	"id" uuid PRIMARY KEY DEFAULT gen_random_uuid(),
	"entry_id" uuid NOT NULL,
	"hackathon_id" uuid NOT NULL,
	"name" text NOT NULL,
	"email" text NOT NULL,
	"display_order" integer DEFAULT 0 NOT NULL,
	"user_id" text,
	"claimed_at" timestamp with time zone,
	"invited_by_id" text,
	"created_at" timestamp with time zone DEFAULT now() NOT NULL
);

CREATE TABLE "judging_evaluation_draft" (
	"id" uuid PRIMARY KEY DEFAULT gen_random_uuid(),
	"hackathon_id" uuid NOT NULL,
	"judge_id" uuid NOT NULL,
	"entry_id" uuid NOT NULL,
	"challenge_id" uuid NOT NULL,
	"appointment_id" uuid,
	"ratings" jsonb NOT NULL,
	"responses" jsonb NOT NULL,
	"deadline_at" timestamp with time zone,
	"revision" integer DEFAULT 0 NOT NULL,
	"updated_at" timestamp with time zone DEFAULT now() NOT NULL
);

CREATE TABLE "judging_evaluation_rating" (
	"evaluation_id" uuid,
	"item_id" uuid,
	"value" integer NOT NULL,
	CONSTRAINT "judging_evaluation_rating_evaluation_id_item_id_pk" PRIMARY KEY("evaluation_id","item_id"),
	CONSTRAINT "judging_eval_rating_value_check" CHECK ("value" between 1 and 5)
);

CREATE TABLE "judging_evaluation_response" (
	"evaluation_id" uuid,
	"item_id" uuid,
	"value" text NOT NULL,
	"is_public" boolean DEFAULT false NOT NULL,
	CONSTRAINT "judging_evaluation_response_evaluation_id_item_id_pk" PRIMARY KEY("evaluation_id","item_id")
);

CREATE TABLE "judging_evaluation_revision" (
	"id" uuid PRIMARY KEY DEFAULT gen_random_uuid(),
	"evaluation_id" uuid NOT NULL,
	"revision" integer NOT NULL,
	"snapshot" jsonb NOT NULL,
	"created_at" timestamp with time zone DEFAULT now() NOT NULL
);

CREATE TABLE "judging_evaluation" (
	"id" uuid PRIMARY KEY DEFAULT gen_random_uuid(),
	"hackathon_id" uuid NOT NULL,
	"judge_id" uuid NOT NULL,
	"entry_id" uuid NOT NULL,
	"challenge_id" uuid NOT NULL,
	"appointment_id" uuid,
	"is_complete" boolean DEFAULT false NOT NULL,
	"revision" integer DEFAULT 1 NOT NULL,
	"submitted_at" timestamp with time zone DEFAULT now() NOT NULL,
	"auto_submitted_at" timestamp with time zone,
	"created_at" timestamp with time zone DEFAULT now() NOT NULL,
	"updated_at" timestamp with time zone DEFAULT now() NOT NULL
);

CREATE TABLE "judging_guest_session" (
	"id" uuid PRIMARY KEY DEFAULT gen_random_uuid(),
	"token_hash" text NOT NULL,
	"link_id" uuid NOT NULL,
	"room_id" uuid NOT NULL,
	"hackathon_id" uuid NOT NULL,
	"judge_id" uuid,
	"user_id" text,
	"admitted_at" timestamp with time zone,
	"admitted_by_id" text,
	"expires_at" timestamp with time zone NOT NULL,
	"completed_at" timestamp with time zone,
	"revoked_at" timestamp with time zone,
	"created_at" timestamp with time zone DEFAULT now() NOT NULL
);

CREATE TABLE "judging_judge" (
	"id" uuid PRIMARY KEY DEFAULT gen_random_uuid(),
	"hackathon_id" uuid NOT NULL,
	"kind" text NOT NULL,
	"user_id" text,
	"display_name" text NOT NULL,
	"created_at" timestamp with time zone DEFAULT now() NOT NULL
);

CREATE TABLE "judging_placement" (
	"id" uuid PRIMARY KEY DEFAULT gen_random_uuid(),
	"hackathon_id" uuid NOT NULL,
	"entry_id" uuid NOT NULL,
	"scope" text DEFAULT 'overall' NOT NULL,
	"scope_label" text DEFAULT 'Overall' NOT NULL,
	"placement" integer NOT NULL,
	"score" numeric(4,2),
	"raw_score" numeric(4,2),
	"evaluation_count" integer DEFAULT 0 NOT NULL,
	"published_at" timestamp with time zone,
	"computed_at" timestamp with time zone DEFAULT now() NOT NULL
);

CREATE TABLE "judging_presence" (
	"id" uuid PRIMARY KEY DEFAULT gen_random_uuid(),
	"judge_id" uuid NOT NULL,
	"room_id" uuid NOT NULL,
	"hackathon_id" uuid NOT NULL,
	"joined_at" timestamp with time zone DEFAULT now() NOT NULL,
	"last_seen_at" timestamp with time zone DEFAULT now() NOT NULL,
	"left_at" timestamp with time zone
);

CREATE TABLE "judging_repo_check" (
	"entry_id" uuid PRIMARY KEY,
	"hackathon_id" uuid NOT NULL,
	"repo_owner" text,
	"repo_name" text,
	"outcome" text NOT NULL,
	"pushed_at" timestamp with time zone,
	"evidence" jsonb,
	"checked_at" timestamp with time zone NOT NULL,
	"decision" text DEFAULT 'pending' NOT NULL,
	"decided_by_id" text,
	"decided_at" timestamp with time zone,
	"note" text,
	"removed_entry" boolean DEFAULT false NOT NULL,
	"removed_deleted_at" timestamp with time zone,
	"repos" jsonb,
	"last_outcome" text
);

CREATE TABLE "judging_room_link" (
	"id" uuid PRIMARY KEY DEFAULT gen_random_uuid(),
	"room_id" uuid NOT NULL,
	"hackathon_id" uuid NOT NULL,
	"created_by_id" text,
	"created_at" timestamp with time zone DEFAULT now() NOT NULL,
	"revoked_at" timestamp with time zone,
	"revoked_by_id" text
);

CREATE TABLE "judging_room" (
	"id" uuid PRIMARY KEY DEFAULT gen_random_uuid(),
	"hackathon_id" uuid NOT NULL,
	"challenge_id" uuid NOT NULL,
	"building_id" uuid,
	"name" text NOT NULL,
	"kind" text DEFAULT 'room' NOT NULL,
	"display_order" integer DEFAULT 0 NOT NULL,
	"archived_at" timestamp with time zone,
	"created_at" timestamp with time zone DEFAULT now() NOT NULL
);

CREATE TABLE "judging_rubric_item" (
	"id" uuid PRIMARY KEY DEFAULT gen_random_uuid(),
	"hackathon_id" uuid NOT NULL,
	"kind" text NOT NULL,
	"label" text NOT NULL,
	"description" text,
	"display_order" integer DEFAULT 0 NOT NULL,
	"required" boolean DEFAULT true NOT NULL,
	"member_visibility" text,
	"guest_visibility" text,
	"created_at" timestamp with time zone DEFAULT now() NOT NULL
);

CREATE TABLE "judging_schedule" (
	"id" uuid PRIMARY KEY DEFAULT gen_random_uuid(),
	"hackathon_id" uuid NOT NULL,
	"window_start" timestamp with time zone NOT NULL,
	"window_end" timestamp with time zone NOT NULL,
	"setup_minutes" integer DEFAULT 2 NOT NULL,
	"judging_minutes" integer DEFAULT 6 NOT NULL,
	"teardown_minutes" integer DEFAULT 2 NOT NULL,
	"same_building_break_minutes" integer DEFAULT 10 NOT NULL,
	"cross_building_break_minutes" integer DEFAULT 20 NOT NULL,
	"reduced_breaks_acknowledged_at" timestamp with time zone,
	"first_result_at" timestamp with time zone,
	"last_rebalanced_at" timestamp with time zone,
	"last_rebalance_changed" integer DEFAULT 0 NOT NULL,
	"created_by_id" text,
	"created_at" timestamp with time zone DEFAULT now() NOT NULL,
	CONSTRAINT "judging_schedule_window_check" CHECK ("window_end" > "window_start"),
	CONSTRAINT "judging_schedule_minutes_check" CHECK (least("setup_minutes", "judging_minutes", "teardown_minutes", "same_building_break_minutes", "cross_building_break_minutes") >= 0)
);

CREATE TABLE "hackathon_point_adjustment" (
	"id" uuid PRIMARY KEY DEFAULT gen_random_uuid(),
	"hackathon_id" uuid NOT NULL,
	"participant_id" uuid NOT NULL,
	"delta" integer NOT NULL,
	"reason" text NOT NULL,
	"actor_id" text,
	"created_at" timestamp with time zone DEFAULT now() NOT NULL,
	CONSTRAINT "point_adjustment_delta_check" CHECK ("delta" <> 0 and "delta" between -1000 and 1000)
);

CREATE TABLE "hackathon_store_item" (
	"id" uuid PRIMARY KEY DEFAULT gen_random_uuid(),
	"hackathon_id" uuid NOT NULL,
	"name" text NOT NULL,
	"description" text,
	"price" integer NOT NULL,
	"stock" integer,
	"sold_out" boolean DEFAULT false NOT NULL,
	"archived" boolean DEFAULT false NOT NULL,
	"display_order" integer DEFAULT 0 NOT NULL,
	"revision" integer DEFAULT 0 NOT NULL,
	"created_at" timestamp with time zone DEFAULT now() NOT NULL,
	"updated_at" timestamp with time zone DEFAULT now() NOT NULL,
	CONSTRAINT "store_item_price_check" CHECK ("price" >= 0 and "stock" >= 0)
);

CREATE TABLE "hackathon_store_purchase" (
	"id" uuid PRIMARY KEY,
	"hackathon_id" uuid NOT NULL,
	"participant_id" uuid,
	"participant_name" text NOT NULL,
	"item_id" uuid,
	"item_name" text NOT NULL,
	"unit_price" integer NOT NULL,
	"quantity" integer NOT NULL,
	"total" integer NOT NULL,
	"stock_tracked" boolean NOT NULL,
	"actor_id" text,
	"created_at" timestamp with time zone DEFAULT now() NOT NULL,
	"voided_at" timestamp with time zone,
	"voided_by_id" text,
	"void_reason" text,
	"restocked" boolean DEFAULT false NOT NULL,
	CONSTRAINT "store_purchase_amount_check" CHECK ("quantity" > 0 and "unit_price" >= 0 and "total" = "unit_price" * "quantity")
);

CREATE TABLE "initiative_application" (
	"id" uuid PRIMARY KEY DEFAULT gen_random_uuid(),
	"initiative_id" uuid NOT NULL,
	"user_id" text NOT NULL,
	"status" text DEFAULT 'pending' NOT NULL,
	"pitch" text,
	"resume_file_name" text,
	"resume_data" text,
	"resume_uploaded_at" timestamp with time zone,
	"applied_at" timestamp with time zone DEFAULT now() NOT NULL,
	"decided_at" timestamp with time zone,
	"decided_by_id" text
);

CREATE TABLE "initiative" (
	"id" uuid PRIMARY KEY DEFAULT gen_random_uuid(),
	"leader_user_id" text NOT NULL,
	"title" text NOT NULL,
	"summary" text,
	"description" text,
	"commitment" text,
	"status" text DEFAULT 'draft' NOT NULL,
	"max_members" integer,
	"archived_at" timestamp with time zone,
	"reviewed_at" timestamp with time zone,
	"reviewed_by_id" text,
	"review_note" text,
	"created_at" timestamp with time zone DEFAULT now() NOT NULL,
	"updated_at" timestamp with time zone DEFAULT now() NOT NULL,
	CONSTRAINT "initiative_max_members_check" CHECK ("max_members" > 0)
);

CREATE TABLE "project_leader" (
	"id" uuid PRIMARY KEY DEFAULT gen_random_uuid(),
	"user_id" text NOT NULL CONSTRAINT "unique_project_leader" UNIQUE,
	"is_active" boolean DEFAULT true NOT NULL,
	"appointed_by" text,
	"created_at" timestamp with time zone DEFAULT now() NOT NULL,
	"updated_at" timestamp with time zone DEFAULT now() NOT NULL
);

CREATE TABLE "club_project" (
	"id" uuid PRIMARY KEY DEFAULT gen_random_uuid(),
	"slug" text NOT NULL CONSTRAINT "club_project_slug_unique" UNIQUE,
	"name" text NOT NULL,
	"status" text DEFAULT 'active' NOT NULL,
	"lead_name" text,
	"summary" text NOT NULL,
	"tech" text[] NOT NULL,
	"repo_url" text,
	"join_url" text,
	"capacity_note" text,
	"term" text,
	"initiative_id" uuid,
	"sort_order" integer DEFAULT 0 NOT NULL,
	"is_published" boolean DEFAULT true NOT NULL,
	"created_at" timestamp with time zone DEFAULT now() NOT NULL,
	"updated_at" timestamp with time zone DEFAULT now() NOT NULL
);

CREATE TABLE "subteam_application" (
	"id" uuid PRIMARY KEY DEFAULT gen_random_uuid(),
	"subteam_id" uuid NOT NULL,
	"user_id" text NOT NULL,
	"status" text DEFAULT 'pending' NOT NULL,
	"answers" jsonb DEFAULT '[]' NOT NULL,
	"note" text,
	"applied_at" timestamp with time zone DEFAULT now() NOT NULL,
	"decided_at" timestamp with time zone,
	"decided_by_id" text,
	"decision_note" text
);

CREATE TABLE "subteam" (
	"id" uuid PRIMARY KEY DEFAULT gen_random_uuid(),
	"name" text NOT NULL,
	"summary" text,
	"description" text,
	"questions" jsonb DEFAULT '[]' NOT NULL,
	"is_open" boolean DEFAULT false NOT NULL,
	"archived_at" timestamp with time zone,
	"created_by_id" text,
	"created_at" timestamp with time zone DEFAULT now() NOT NULL,
	"updated_at" timestamp with time zone DEFAULT now() NOT NULL
);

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

CREATE TABLE "audit_logs" (
	"id" uuid PRIMARY KEY DEFAULT gen_random_uuid(),
	"user_id" text,
	"action" text NOT NULL,
	"resource_id" text,
	"metadata" jsonb,
	"severity" "security_severity" DEFAULT 'info'::"security_severity" NOT NULL,
	"created_at" timestamp with time zone DEFAULT now() NOT NULL
);

CREATE TABLE "system_settings" (
	"id" text PRIMARY KEY DEFAULT 'default',
	"system_name" text DEFAULT 'DSGT Query Engine' NOT NULL,
	"maintenance_mode" boolean DEFAULT false NOT NULL,
	"require_email_verification" boolean DEFAULT true NOT NULL,
	"max_event_capacity" integer DEFAULT 500 NOT NULL,
	"allow_public_registration" boolean DEFAULT true NOT NULL,
	"updated_at" timestamp with time zone DEFAULT now() NOT NULL
);

CREATE TABLE "status_sample" (
	"bucket_start" timestamp with time zone,
	"instance_id" text,
	"requests" integer DEFAULT 0 NOT NULL,
	"errors" integer DEFAULT 0 NOT NULL,
	"p50_ms" integer DEFAULT 0 NOT NULL,
	"p95_ms" integer DEFAULT 0 NOT NULL,
	"p99_ms" integer,
	"db_ok" boolean DEFAULT true NOT NULL,
	"db_ms" integer DEFAULT 0 NOT NULL,
	CONSTRAINT "status_sample_bucket_start_instance_id_pk" PRIMARY KEY("bucket_start","instance_id")
);

CREATE TABLE "hackathon_volunteer_application" (
	"id" uuid PRIMARY KEY DEFAULT gen_random_uuid(),
	"user_id" text NOT NULL,
	"hackathon_id" uuid NOT NULL,
	"status" text DEFAULT 'pending' NOT NULL,
	"mode" text DEFAULT 'in_person' NOT NULL,
	"answers" jsonb NOT NULL,
	"reviewed_by_id" text,
	"reviewed_at" timestamp with time zone,
	"checked_in_at" timestamp with time zone,
	"checked_in_by_id" text,
	"created_at" timestamp with time zone DEFAULT now() NOT NULL,
	"updated_at" timestamp with time zone DEFAULT now() NOT NULL
);

CREATE INDEX "account_user_id_idx" ON "account" ("userId");
CREATE INDEX "session_user_id_idx" ON "session" ("userId");
CREATE INDEX "user_email_idx" ON "user" ("email");
CREATE UNIQUE INDEX "user_email_lower_unique_idx" ON "user" (lower("email"));
CREATE INDEX "user_name_idx" ON "user" ("name");
CREATE INDEX "member_active_type_idx" ON "member" ("is_active","member_type");
CREATE INDEX "history_member_id_idx" ON "membership_history" ("member_id");
CREATE UNIQUE INDEX "discord_link_user_idx" ON "discord_link" ("user_id");
CREATE UNIQUE INDEX "discord_link_discord_user_idx" ON "discord_link" ("discord_user_id");
CREATE INDEX "hackathon_announcement_recipient_pending_idx" ON "hackathon_announcement_recipient" ("announcement_id","sent_at");
CREATE UNIQUE INDEX "announcement_recipient_announcement_user_idx" ON "hackathon_announcement_recipient" ("announcement_id","user_id");
CREATE INDEX "hackathon_announcement_hackathon_id_idx" ON "hackathon_announcement" ("hackathon_id");
CREATE UNIQUE INDEX "hackathon_application_draft_user_hackathon_idx" ON "hackathon_application_draft" ("user_id","hackathon_id");
CREATE UNIQUE INDEX "hackathon_ban_email_idx" ON "hackathon_ban" ("email");
CREATE UNIQUE INDEX "check_in_flag_attempt_idx" ON "hackathon_check_in_flag" ("participant_id","event_id","conflict_event_id");
CREATE INDEX "check_in_flag_hackathon_idx" ON "hackathon_check_in_flag" ("hackathon_id");
CREATE INDEX "event_attendee_participant_id_idx" ON "hackathon_event_attendee" ("participant_id");
CREATE UNIQUE INDEX "event_attendee_event_participant_idx" ON "hackathon_event_attendee" ("event_id","participant_id");
CREATE INDEX "event_hackathon_id_idx" ON "hackathon_event" ("hackathon_id");
CREATE INDEX "event_type_idx" ON "hackathon_event" ("type");
CREATE UNIQUE INDEX "event_check_in_code_idx" ON "hackathon_event" ("hackathon_id","check_in_code") WHERE "check_in_code" is not null;
CREATE INDEX "hackathon_interest_user_id_idx" ON "hackathon_interest" ("user_id");
CREATE UNIQUE INDEX "hackathon_interest_hackathon_user_idx" ON "hackathon_interest" ("hackathon_id","user_id");
CREATE INDEX "participant_user_id_idx" ON "hackathon_participant" ("user_id");
CREATE INDEX "participant_team_id_idx" ON "hackathon_participant" ("team_id");
CREATE INDEX "participant_hackathon_status_idx" ON "hackathon_participant" ("hackathon_id","registration_status","registered_at");
CREATE UNIQUE INDEX "hackathon_participant_hackathon_user_idx" ON "hackathon_participant" ("hackathon_id","user_id");
CREATE UNIQUE INDEX "hackathon_participant_discord_idx" ON "hackathon_participant" ("hackathon_id","discord_user_id") WHERE "discord_user_id" is not null;
CREATE INDEX "project_hackathon_id_idx" ON "hackathon_project" ("hackathon_id");
CREATE INDEX "project_team_id_idx" ON "hackathon_project" ("team_id");
CREATE INDEX "project_status_idx" ON "hackathon_project" ("status");
CREATE UNIQUE INDEX "project_solo_submitter_idx" ON "hackathon_project" ("hackathon_id","submitted_by_id") WHERE "team_id" is null;
CREATE UNIQUE INDEX "project_team_submission_idx" ON "hackathon_project" ("hackathon_id","team_id") WHERE "team_id" is not null;
CREATE INDEX "team_hackathon_id_idx" ON "hackathon_team" ("hackathon_id");
CREATE INDEX "team_captain_id_idx" ON "hackathon_team" ("captain_id");
CREATE INDEX "hackathon_status_idx" ON "hackathon" ("status");
CREATE UNIQUE INDEX "event_check_in_event_user_idx" ON "event_check_in" ("event_id","user_id");
CREATE INDEX "event_check_in_user_id_idx" ON "event_check_in" ("user_id");
CREATE UNIQUE INDEX "event_bootcamp_session_idx" ON "event" ("bootcamp_week","bootcamp_term");
CREATE INDEX "event_bootcamp_term_idx" ON "event" ("bootcamp_term");
CREATE UNIQUE INDEX "bootcamp_workshop_term_week_idx" ON "bootcamp_workshop" ("term","week");
CREATE INDEX "bootcamp_workshop_term_published_idx" ON "bootcamp_workshop" ("term","is_published");
CREATE UNIQUE INDEX "result_unique_placing" ON "hackathon_result" ("hackathon_id","project_id","track");
CREATE INDEX "assignment_hackathon_id_idx" ON "judge_assignment" ("hackathon_id");
CREATE UNIQUE INDEX "assignment_judge_hackathon_idx" ON "judge_assignment" ("judge_id","hackathon_id");
CREATE UNIQUE INDEX "judge_interest_edition_email_idx" ON "judge_interest" ("edition","email");
CREATE INDEX "vote_project_id_idx" ON "judge_vote" ("project_id");
CREATE UNIQUE INDEX "vote_unique_idx" ON "judge_vote" ("judge_id","project_id");
CREATE INDEX "judge_hackathon_id_idx" ON "judge" ("hackathon_id");
CREATE UNIQUE INDEX "judge_user_hackathon_idx" ON "judge" ("user_id","hackathon_id");
CREATE INDEX "judging_project_hackathon_id_idx" ON "judging_project" ("hackathon_id");
CREATE INDEX "judging_project_table_idx" ON "judging_project" ("table_number");
CREATE UNIQUE INDEX "judging_project_table_unique" ON "judging_project" ("hackathon_id","table_number");
CREATE UNIQUE INDEX "judging_project_source_unique" ON "judging_project" ("source_project_id") WHERE "source_project_id" is not null;
CREATE UNIQUE INDEX "judging_announcement_global_idx" ON "judging_announcement" ("hackathon_id") WHERE "room_id" is null and "cleared_at" is null;
CREATE UNIQUE INDEX "judging_announcement_room_idx" ON "judging_announcement" ("room_id") WHERE "room_id" is not null and "cleared_at" is null;
CREATE UNIQUE INDEX "judging_appointment_task_idx" ON "judging_appointment" ("schedule_id","entry_id","challenge_id");
CREATE UNIQUE INDEX "judging_appointment_room_slot_idx" ON "judging_appointment" ("schedule_id","room_id","starts_at");
CREATE INDEX "judging_appointment_entry_idx" ON "judging_appointment" ("entry_id");
CREATE INDEX "judging_appointment_judge_idx" ON "judging_appointment" ("assigned_judge_id");
CREATE UNIQUE INDEX "judging_building_name_idx" ON "judging_building" ("hackathon_id","name");
CREATE INDEX "judging_challenge_hackathon_idx" ON "judging_challenge" ("hackathon_id");
CREATE UNIQUE INDEX "judging_challenge_label_idx" ON "judging_challenge" ("hackathon_id","label","is_group");
CREATE UNIQUE INDEX "judging_claim_link_member_idx" ON "judging_claim_link" ("member_id");
CREATE UNIQUE INDEX "judging_claim_link_token_idx" ON "judging_claim_link" ("token") WHERE "token" is not null;
CREATE UNIQUE INDEX "judging_deliberation_entry_idx" ON "judging_deliberation_entry" ("section_id","entry_id");
CREATE INDEX "judging_deliberation_section_judge_idx" ON "judging_deliberation_section" ("judge_id");
CREATE INDEX "judging_entry_hackathon_idx" ON "judging_entry" ("hackathon_id");
CREATE UNIQUE INDEX "judging_entry_submission_url_idx" ON "judging_entry" ("hackathon_id","submission_url") WHERE "submission_url" is not null;
CREATE UNIQUE INDEX "judging_entry_source_project_idx" ON "judging_entry" ("hackathon_id","source_project_id") WHERE "source_project_id" is not null;
CREATE INDEX "judging_entry_challenge_challenge_idx" ON "judging_entry_challenge" ("challenge_id");
CREATE INDEX "judging_entry_member_entry_idx" ON "judging_entry_member" ("entry_id");
CREATE INDEX "judging_entry_member_email_idx" ON "judging_entry_member" ("hackathon_id","email");
CREATE UNIQUE INDEX "judging_entry_member_user_idx" ON "judging_entry_member" ("hackathon_id","user_id") WHERE "user_id" is not null;
CREATE UNIQUE INDEX "judging_evaluation_draft_task_idx" ON "judging_evaluation_draft" ("judge_id","entry_id","challenge_id");
CREATE INDEX "judging_evaluation_draft_deadline_idx" ON "judging_evaluation_draft" ("hackathon_id","deadline_at") WHERE "deadline_at" is not null;
CREATE INDEX "judging_evaluation_revision_eval_idx" ON "judging_evaluation_revision" ("evaluation_id");
CREATE UNIQUE INDEX "judging_evaluation_task_idx" ON "judging_evaluation" ("judge_id","entry_id","challenge_id");
CREATE INDEX "judging_evaluation_entry_idx" ON "judging_evaluation" ("entry_id","challenge_id");
CREATE INDEX "judging_evaluation_hackathon_idx" ON "judging_evaluation" ("hackathon_id");
CREATE UNIQUE INDEX "judging_guest_session_token_idx" ON "judging_guest_session" ("token_hash");
CREATE INDEX "judging_guest_session_link_idx" ON "judging_guest_session" ("link_id");
CREATE INDEX "judging_judge_hackathon_idx" ON "judging_judge" ("hackathon_id");
CREATE UNIQUE INDEX "judging_judge_member_idx" ON "judging_judge" ("hackathon_id","user_id") WHERE "kind" = 'member';
CREATE UNIQUE INDEX "judging_placement_unique_idx" ON "judging_placement" ("hackathon_id","scope","entry_id");
CREATE UNIQUE INDEX "judging_presence_open_idx" ON "judging_presence" ("judge_id") WHERE "left_at" is null;
CREATE INDEX "judging_presence_room_idx" ON "judging_presence" ("room_id");
CREATE INDEX "judging_repo_check_hackathon_idx" ON "judging_repo_check" ("hackathon_id");
CREATE UNIQUE INDEX "judging_room_link_active_idx" ON "judging_room_link" ("room_id") WHERE "revoked_at" is null;
CREATE INDEX "judging_room_hackathon_idx" ON "judging_room" ("hackathon_id");
CREATE UNIQUE INDEX "judging_room_name_idx" ON "judging_room" ("hackathon_id","building_id","name") WHERE "archived_at" is null;
CREATE INDEX "judging_rubric_item_hackathon_idx" ON "judging_rubric_item" ("hackathon_id");
CREATE UNIQUE INDEX "judging_schedule_hackathon_idx" ON "judging_schedule" ("hackathon_id");
CREATE INDEX "point_adjustment_participant_idx" ON "hackathon_point_adjustment" ("hackathon_id","participant_id");
CREATE INDEX "store_item_hackathon_idx" ON "hackathon_store_item" ("hackathon_id");
CREATE INDEX "store_purchase_hackathon_idx" ON "hackathon_store_purchase" ("hackathon_id","created_at");
CREATE INDEX "store_purchase_participant_idx" ON "hackathon_store_purchase" ("participant_id");
CREATE INDEX "initiative_application_user_idx" ON "initiative_application" ("user_id");
CREATE UNIQUE INDEX "initiative_application_initiative_user_idx" ON "initiative_application" ("initiative_id","user_id");
CREATE INDEX "initiative_leader_idx" ON "initiative" ("leader_user_id");
CREATE INDEX "initiative_status_idx" ON "initiative" ("status");
CREATE INDEX "club_project_status_idx" ON "club_project" ("status");
CREATE INDEX "club_project_published_idx" ON "club_project" ("is_published");
CREATE INDEX "subteam_application_subteam_idx" ON "subteam_application" ("subteam_id");
CREATE INDEX "subteam_application_user_idx" ON "subteam_application" ("user_id");
CREATE UNIQUE INDEX "subteam_application_active_idx" ON "subteam_application" ("subteam_id","user_id") WHERE "status" in ('pending', 'accepted');
CREATE INDEX "subteam_archived_idx" ON "subteam" ("archived_at");
CREATE INDEX "stripe_payment_customer_email_idx" ON "stripe_payment" ("customer_email");
CREATE INDEX "stripe_payment_linked_user_id_idx" ON "stripe_payment" ("linked_user_id");
CREATE INDEX "stripe_payment_intent_id_idx" ON "stripe_payment" ("stripe_payment_intent_id");
CREATE INDEX "audit_user_id_idx" ON "audit_logs" ("user_id");
CREATE INDEX "audit_action_idx" ON "audit_logs" ("action");
CREATE INDEX "audit_created_at_idx" ON "audit_logs" ("created_at");
CREATE INDEX "audit_severity_idx" ON "audit_logs" ("severity");
CREATE UNIQUE INDEX "hackathon_volunteer_application_user_hackathon_idx" ON "hackathon_volunteer_application" ("user_id","hackathon_id");
CREATE INDEX "hackathon_volunteer_application_hackathon_status_idx" ON "hackathon_volunteer_application" ("hackathon_id","status");
CREATE INDEX "hackathon_volunteer_application_hackathon_mode_idx" ON "hackathon_volunteer_application" ("hackathon_id","mode");
ALTER TABLE "account" ADD CONSTRAINT "account_userId_user_id_fk" FOREIGN KEY ("userId") REFERENCES "user"("id") ON DELETE CASCADE;
ALTER TABLE "session" ADD CONSTRAINT "session_userId_user_id_fk" FOREIGN KEY ("userId") REFERENCES "user"("id") ON DELETE CASCADE;
ALTER TABLE "member" ADD CONSTRAINT "member_user_id_user_id_fk" FOREIGN KEY ("user_id") REFERENCES "user"("id") ON DELETE CASCADE;
ALTER TABLE "membership_history" ADD CONSTRAINT "membership_history_member_id_member_id_fk" FOREIGN KEY ("member_id") REFERENCES "member"("id") ON DELETE CASCADE;
ALTER TABLE "user_profile" ADD CONSTRAINT "user_profile_user_id_user_id_fk" FOREIGN KEY ("user_id") REFERENCES "user"("id") ON DELETE CASCADE;
ALTER TABLE "member_resume" ADD CONSTRAINT "member_resume_user_id_user_id_fk" FOREIGN KEY ("user_id") REFERENCES "user"("id") ON DELETE CASCADE;
ALTER TABLE "discord_link" ADD CONSTRAINT "discord_link_user_id_user_id_fkey" FOREIGN KEY ("user_id") REFERENCES "user"("id") ON DELETE CASCADE;
ALTER TABLE "hackathon_announcement_recipient" ADD CONSTRAINT "hackathon_announcement_recipient_user_id_user_id_fk" FOREIGN KEY ("user_id") REFERENCES "user"("id") ON DELETE CASCADE;
ALTER TABLE "hackathon_announcement_recipient" ADD CONSTRAINT "announcement_recipient_announcement_id_fk" FOREIGN KEY ("announcement_id") REFERENCES "hackathon_announcement"("id") ON DELETE CASCADE;
ALTER TABLE "hackathon_announcement" ADD CONSTRAINT "hackathon_announcement_hackathon_id_hackathon_id_fk" FOREIGN KEY ("hackathon_id") REFERENCES "hackathon"("id") ON DELETE CASCADE;
ALTER TABLE "hackathon_announcement" ADD CONSTRAINT "hackathon_announcement_created_by_id_user_id_fk" FOREIGN KEY ("created_by_id") REFERENCES "user"("id") ON DELETE SET NULL;
ALTER TABLE "hackathon_application_draft" ADD CONSTRAINT "hackathon_application_draft_user_id_user_id_fkey" FOREIGN KEY ("user_id") REFERENCES "user"("id") ON DELETE CASCADE;
ALTER TABLE "hackathon_application_draft" ADD CONSTRAINT "hackathon_application_draft_hackathon_id_hackathon_id_fkey" FOREIGN KEY ("hackathon_id") REFERENCES "hackathon"("id") ON DELETE CASCADE;
ALTER TABLE "hackathon_ban" ADD CONSTRAINT "hackathon_ban_banned_by_user_id_fk" FOREIGN KEY ("banned_by") REFERENCES "user"("id") ON DELETE SET NULL;
ALTER TABLE "hackathon_check_in_flag" ADD CONSTRAINT "hackathon_check_in_flag_hackathon_id_hackathon_id_fk" FOREIGN KEY ("hackathon_id") REFERENCES "hackathon"("id") ON DELETE CASCADE;
ALTER TABLE "hackathon_check_in_flag" ADD CONSTRAINT "hackathon_check_in_flag_attempted_by_id_user_id_fk" FOREIGN KEY ("attempted_by_id") REFERENCES "user"("id") ON DELETE SET NULL;
ALTER TABLE "hackathon_check_in_flag" ADD CONSTRAINT "hackathon_check_in_flag_dismissed_by_id_user_id_fk" FOREIGN KEY ("dismissed_by_id") REFERENCES "user"("id") ON DELETE SET NULL;
ALTER TABLE "hackathon_check_in_flag" ADD CONSTRAINT "check_in_flag_participant_fk" FOREIGN KEY ("participant_id") REFERENCES "hackathon_participant"("id") ON DELETE CASCADE;
ALTER TABLE "hackathon_check_in_flag" ADD CONSTRAINT "check_in_flag_event_fk" FOREIGN KEY ("event_id") REFERENCES "hackathon_event"("id") ON DELETE SET NULL;
ALTER TABLE "hackathon_check_in_flag" ADD CONSTRAINT "check_in_flag_conflict_event_fk" FOREIGN KEY ("conflict_event_id") REFERENCES "hackathon_event"("id") ON DELETE SET NULL;
ALTER TABLE "hackathon_event_attendee" ADD CONSTRAINT "hackathon_event_attendee_event_id_hackathon_event_id_fk" FOREIGN KEY ("event_id") REFERENCES "hackathon_event"("id") ON DELETE CASCADE;
ALTER TABLE "hackathon_event_attendee" ADD CONSTRAINT "event_attendee_participant_id_fk" FOREIGN KEY ("participant_id") REFERENCES "hackathon_participant"("id") ON DELETE CASCADE;
ALTER TABLE "hackathon_event_attendee" ADD CONSTRAINT "event_attendee_checked_in_by_fk" FOREIGN KEY ("checked_in_by_id") REFERENCES "user"("id") ON DELETE SET NULL;
ALTER TABLE "hackathon_event" ADD CONSTRAINT "hackathon_event_hackathon_id_hackathon_id_fk" FOREIGN KEY ("hackathon_id") REFERENCES "hackathon"("id") ON DELETE CASCADE;
ALTER TABLE "hackathon_interest" ADD CONSTRAINT "hackathon_interest_hackathon_id_hackathon_id_fk" FOREIGN KEY ("hackathon_id") REFERENCES "hackathon"("id") ON DELETE CASCADE;
ALTER TABLE "hackathon_interest" ADD CONSTRAINT "hackathon_interest_user_id_user_id_fk" FOREIGN KEY ("user_id") REFERENCES "user"("id") ON DELETE CASCADE;
ALTER TABLE "hackathon_participant" ADD CONSTRAINT "hackathon_participant_hackathon_id_hackathon_id_fk" FOREIGN KEY ("hackathon_id") REFERENCES "hackathon"("id") ON DELETE CASCADE;
ALTER TABLE "hackathon_participant" ADD CONSTRAINT "hackathon_participant_user_id_user_id_fk" FOREIGN KEY ("user_id") REFERENCES "user"("id") ON DELETE CASCADE;
ALTER TABLE "hackathon_participant" ADD CONSTRAINT "hackathon_participant_member_id_member_id_fk" FOREIGN KEY ("member_id") REFERENCES "member"("id") ON DELETE SET NULL;
ALTER TABLE "hackathon_participant" ADD CONSTRAINT "hackathon_participant_team_id_hackathon_team_id_fk" FOREIGN KEY ("team_id") REFERENCES "hackathon_team"("id") ON DELETE SET NULL;
ALTER TABLE "hackathon_project" ADD CONSTRAINT "hackathon_project_hackathon_id_hackathon_id_fk" FOREIGN KEY ("hackathon_id") REFERENCES "hackathon"("id") ON DELETE CASCADE;
ALTER TABLE "hackathon_project" ADD CONSTRAINT "hackathon_project_team_id_hackathon_team_id_fk" FOREIGN KEY ("team_id") REFERENCES "hackathon_team"("id") ON DELETE CASCADE;
ALTER TABLE "hackathon_project" ADD CONSTRAINT "hackathon_project_submitted_by_id_hackathon_participant_id_fk" FOREIGN KEY ("submitted_by_id") REFERENCES "hackathon_participant"("id") ON DELETE SET NULL;
ALTER TABLE "hackathon_team" ADD CONSTRAINT "hackathon_team_hackathon_id_hackathon_id_fk" FOREIGN KEY ("hackathon_id") REFERENCES "hackathon"("id") ON DELETE CASCADE;
ALTER TABLE "hackathon_team" ADD CONSTRAINT "hackathon_team_captain_id_user_id_fk" FOREIGN KEY ("captain_id") REFERENCES "user"("id") ON DELETE CASCADE;
ALTER TABLE "admin" ADD CONSTRAINT "admin_user_id_user_id_fk" FOREIGN KEY ("user_id") REFERENCES "user"("id") ON DELETE CASCADE;
ALTER TABLE "event_check_in" ADD CONSTRAINT "event_check_in_event_id_event_id_fk" FOREIGN KEY ("event_id") REFERENCES "event"("id") ON DELETE CASCADE;
ALTER TABLE "event_check_in" ADD CONSTRAINT "event_check_in_user_id_user_id_fk" FOREIGN KEY ("user_id") REFERENCES "user"("id") ON DELETE CASCADE;
ALTER TABLE "event_check_in" ADD CONSTRAINT "event_check_in_member_id_member_id_fk" FOREIGN KEY ("member_id") REFERENCES "member"("id") ON DELETE SET NULL;
ALTER TABLE "event" ADD CONSTRAINT "event_created_by_id_user_id_fk" FOREIGN KEY ("created_by_id") REFERENCES "user"("id") ON DELETE CASCADE;
ALTER TABLE "hackathon_result" ADD CONSTRAINT "hackathon_result_hackathon_id_hackathon_id_fk" FOREIGN KEY ("hackathon_id") REFERENCES "hackathon"("id") ON DELETE CASCADE;
ALTER TABLE "hackathon_result" ADD CONSTRAINT "hackathon_result_project_id_judging_project_id_fk" FOREIGN KEY ("project_id") REFERENCES "judging_project"("id") ON DELETE CASCADE;
ALTER TABLE "hackathon_result" ADD CONSTRAINT "hackathon_result_source_project_id_hackathon_project_id_fk" FOREIGN KEY ("source_project_id") REFERENCES "hackathon_project"("id") ON DELETE SET NULL;
ALTER TABLE "judge_assignment" ADD CONSTRAINT "judge_assignment_judge_id_judge_id_fk" FOREIGN KEY ("judge_id") REFERENCES "judge"("id") ON DELETE CASCADE;
ALTER TABLE "judge_assignment" ADD CONSTRAINT "judge_assignment_hackathon_id_hackathon_id_fk" FOREIGN KEY ("hackathon_id") REFERENCES "hackathon"("id") ON DELETE CASCADE;
ALTER TABLE "judge_vote" ADD CONSTRAINT "judge_vote_judge_id_judge_id_fk" FOREIGN KEY ("judge_id") REFERENCES "judge"("id") ON DELETE CASCADE;
ALTER TABLE "judge_vote" ADD CONSTRAINT "judge_vote_project_id_judging_project_id_fk" FOREIGN KEY ("project_id") REFERENCES "judging_project"("id") ON DELETE CASCADE;
ALTER TABLE "judge" ADD CONSTRAINT "judge_user_id_user_id_fk" FOREIGN KEY ("user_id") REFERENCES "user"("id") ON DELETE CASCADE;
ALTER TABLE "judge" ADD CONSTRAINT "judge_hackathon_id_hackathon_id_fk" FOREIGN KEY ("hackathon_id") REFERENCES "hackathon"("id") ON DELETE CASCADE;
ALTER TABLE "judge" ADD CONSTRAINT "judge_checked_in_by_id_user_id_fkey" FOREIGN KEY ("checked_in_by_id") REFERENCES "user"("id") ON DELETE SET NULL;
ALTER TABLE "judging_project" ADD CONSTRAINT "judging_project_hackathon_id_hackathon_id_fk" FOREIGN KEY ("hackathon_id") REFERENCES "hackathon"("id") ON DELETE CASCADE;
ALTER TABLE "judging_project" ADD CONSTRAINT "judging_project_source_project_id_hackathon_project_id_fk" FOREIGN KEY ("source_project_id") REFERENCES "hackathon_project"("id") ON DELETE SET NULL;
ALTER TABLE "judging_announcement" ADD CONSTRAINT "judging_announcement_hackathon_id_hackathon_id_fk" FOREIGN KEY ("hackathon_id") REFERENCES "hackathon"("id") ON DELETE CASCADE;
ALTER TABLE "judging_announcement" ADD CONSTRAINT "judging_announcement_room_id_judging_room_id_fk" FOREIGN KEY ("room_id") REFERENCES "judging_room"("id") ON DELETE CASCADE;
ALTER TABLE "judging_announcement" ADD CONSTRAINT "judging_announcement_created_by_id_user_id_fk" FOREIGN KEY ("created_by_id") REFERENCES "user"("id") ON DELETE SET NULL;
ALTER TABLE "judging_appointment" ADD CONSTRAINT "judging_appointment_schedule_id_judging_schedule_id_fk" FOREIGN KEY ("schedule_id") REFERENCES "judging_schedule"("id") ON DELETE CASCADE;
ALTER TABLE "judging_appointment" ADD CONSTRAINT "judging_appointment_hackathon_id_hackathon_id_fk" FOREIGN KEY ("hackathon_id") REFERENCES "hackathon"("id") ON DELETE CASCADE;
ALTER TABLE "judging_appointment" ADD CONSTRAINT "judging_appointment_entry_id_judging_entry_id_fk" FOREIGN KEY ("entry_id") REFERENCES "judging_entry"("id") ON DELETE CASCADE;
ALTER TABLE "judging_appointment" ADD CONSTRAINT "judging_appointment_room_id_judging_room_id_fk" FOREIGN KEY ("room_id") REFERENCES "judging_room"("id") ON DELETE CASCADE;
ALTER TABLE "judging_appointment" ADD CONSTRAINT "judging_appointment_assigned_judge_id_judging_judge_id_fk" FOREIGN KEY ("assigned_judge_id") REFERENCES "judging_judge"("id") ON DELETE SET NULL;
ALTER TABLE "judging_appointment" ADD CONSTRAINT "judging_appointment_challenge_fk" FOREIGN KEY ("challenge_id") REFERENCES "judging_challenge"("id") ON DELETE CASCADE;
ALTER TABLE "judging_building" ADD CONSTRAINT "judging_building_hackathon_id_hackathon_id_fk" FOREIGN KEY ("hackathon_id") REFERENCES "hackathon"("id") ON DELETE CASCADE;
ALTER TABLE "judging_challenge" ADD CONSTRAINT "judging_challenge_hackathon_id_hackathon_id_fk" FOREIGN KEY ("hackathon_id") REFERENCES "hackathon"("id") ON DELETE CASCADE;
ALTER TABLE "judging_challenge" ADD CONSTRAINT "judging_challenge_parent_fk" FOREIGN KEY ("parent_id") REFERENCES "judging_challenge"("id") ON DELETE SET NULL;
ALTER TABLE "judging_claim_link" ADD CONSTRAINT "judging_claim_link_member_id_judging_entry_member_id_fk" FOREIGN KEY ("member_id") REFERENCES "judging_entry_member"("id") ON DELETE CASCADE;
ALTER TABLE "judging_claim_link" ADD CONSTRAINT "judging_claim_link_hackathon_id_hackathon_id_fk" FOREIGN KEY ("hackathon_id") REFERENCES "hackathon"("id") ON DELETE CASCADE;
ALTER TABLE "judging_claim_link" ADD CONSTRAINT "judging_claim_link_consumed_by_id_user_id_fk" FOREIGN KEY ("consumed_by_id") REFERENCES "user"("id") ON DELETE SET NULL;
ALTER TABLE "judging_config" ADD CONSTRAINT "judging_config_hackathon_id_hackathon_id_fk" FOREIGN KEY ("hackathon_id") REFERENCES "hackathon"("id") ON DELETE CASCADE;
ALTER TABLE "judging_config" ADD CONSTRAINT "judging_config_inventory_locked_by_id_user_id_fk" FOREIGN KEY ("inventory_locked_by_id") REFERENCES "user"("id") ON DELETE SET NULL;
ALTER TABLE "judging_deliberation_entry" ADD CONSTRAINT "judging_deliberation_entry_entry_id_judging_entry_id_fk" FOREIGN KEY ("entry_id") REFERENCES "judging_entry"("id") ON DELETE CASCADE;
ALTER TABLE "judging_deliberation_entry" ADD CONSTRAINT "judging_deliberation_entry_section_fk" FOREIGN KEY ("section_id") REFERENCES "judging_deliberation_section"("id") ON DELETE CASCADE;
ALTER TABLE "judging_deliberation_section" ADD CONSTRAINT "judging_deliberation_section_judge_id_judging_judge_id_fk" FOREIGN KEY ("judge_id") REFERENCES "judging_judge"("id") ON DELETE CASCADE;
ALTER TABLE "judging_entry" ADD CONSTRAINT "judging_entry_hackathon_id_hackathon_id_fk" FOREIGN KEY ("hackathon_id") REFERENCES "hackathon"("id") ON DELETE CASCADE;
ALTER TABLE "judging_entry" ADD CONSTRAINT "judging_entry_deleted_by_id_user_id_fk" FOREIGN KEY ("deleted_by_id") REFERENCES "user"("id") ON DELETE SET NULL;
ALTER TABLE "judging_entry" ADD CONSTRAINT "judging_entry_prize_ineligible_by_id_user_id_fk" FOREIGN KEY ("prize_ineligible_by_id") REFERENCES "user"("id") ON DELETE SET NULL;
ALTER TABLE "judging_entry" ADD CONSTRAINT "judging_entry_source_project_fk" FOREIGN KEY ("source_project_id") REFERENCES "hackathon_project"("id") ON DELETE SET NULL;
ALTER TABLE "judging_entry_challenge" ADD CONSTRAINT "judging_entry_challenge_entry_id_judging_entry_id_fk" FOREIGN KEY ("entry_id") REFERENCES "judging_entry"("id") ON DELETE CASCADE;
ALTER TABLE "judging_entry_challenge" ADD CONSTRAINT "judging_entry_challenge_hackathon_id_hackathon_id_fk" FOREIGN KEY ("hackathon_id") REFERENCES "hackathon"("id") ON DELETE CASCADE;
ALTER TABLE "judging_entry_challenge" ADD CONSTRAINT "judging_entry_challenge_challenge_fk" FOREIGN KEY ("challenge_id") REFERENCES "judging_challenge"("id") ON DELETE CASCADE;
ALTER TABLE "judging_entry_member" ADD CONSTRAINT "judging_entry_member_entry_id_judging_entry_id_fk" FOREIGN KEY ("entry_id") REFERENCES "judging_entry"("id") ON DELETE CASCADE;
ALTER TABLE "judging_entry_member" ADD CONSTRAINT "judging_entry_member_hackathon_id_hackathon_id_fk" FOREIGN KEY ("hackathon_id") REFERENCES "hackathon"("id") ON DELETE CASCADE;
ALTER TABLE "judging_entry_member" ADD CONSTRAINT "judging_entry_member_user_id_user_id_fk" FOREIGN KEY ("user_id") REFERENCES "user"("id") ON DELETE SET NULL;
ALTER TABLE "judging_entry_member" ADD CONSTRAINT "judging_entry_member_invited_by_id_user_id_fk" FOREIGN KEY ("invited_by_id") REFERENCES "user"("id") ON DELETE SET NULL;
ALTER TABLE "judging_evaluation_draft" ADD CONSTRAINT "judging_evaluation_draft_hackathon_id_hackathon_id_fk" FOREIGN KEY ("hackathon_id") REFERENCES "hackathon"("id") ON DELETE CASCADE;
ALTER TABLE "judging_evaluation_draft" ADD CONSTRAINT "judging_evaluation_draft_judge_id_judging_judge_id_fk" FOREIGN KEY ("judge_id") REFERENCES "judging_judge"("id") ON DELETE CASCADE;
ALTER TABLE "judging_evaluation_draft" ADD CONSTRAINT "judging_evaluation_draft_entry_id_judging_entry_id_fk" FOREIGN KEY ("entry_id") REFERENCES "judging_entry"("id") ON DELETE CASCADE;
ALTER TABLE "judging_evaluation_draft" ADD CONSTRAINT "judging_eval_draft_challenge_fk" FOREIGN KEY ("challenge_id") REFERENCES "judging_challenge"("id") ON DELETE CASCADE;
ALTER TABLE "judging_evaluation_draft" ADD CONSTRAINT "judging_eval_draft_appointment_fk" FOREIGN KEY ("appointment_id") REFERENCES "judging_appointment"("id") ON DELETE SET NULL;
ALTER TABLE "judging_evaluation_rating" ADD CONSTRAINT "judging_eval_rating_evaluation_fk" FOREIGN KEY ("evaluation_id") REFERENCES "judging_evaluation"("id") ON DELETE CASCADE;
ALTER TABLE "judging_evaluation_rating" ADD CONSTRAINT "judging_eval_rating_item_fk" FOREIGN KEY ("item_id") REFERENCES "judging_rubric_item"("id") ON DELETE CASCADE;
ALTER TABLE "judging_evaluation_response" ADD CONSTRAINT "judging_eval_response_evaluation_fk" FOREIGN KEY ("evaluation_id") REFERENCES "judging_evaluation"("id") ON DELETE CASCADE;
ALTER TABLE "judging_evaluation_response" ADD CONSTRAINT "judging_eval_response_item_fk" FOREIGN KEY ("item_id") REFERENCES "judging_rubric_item"("id") ON DELETE CASCADE;
ALTER TABLE "judging_evaluation_revision" ADD CONSTRAINT "judging_eval_revision_evaluation_fk" FOREIGN KEY ("evaluation_id") REFERENCES "judging_evaluation"("id") ON DELETE CASCADE;
ALTER TABLE "judging_evaluation" ADD CONSTRAINT "judging_evaluation_hackathon_id_hackathon_id_fk" FOREIGN KEY ("hackathon_id") REFERENCES "hackathon"("id") ON DELETE CASCADE;
ALTER TABLE "judging_evaluation" ADD CONSTRAINT "judging_evaluation_judge_id_judging_judge_id_fk" FOREIGN KEY ("judge_id") REFERENCES "judging_judge"("id") ON DELETE CASCADE;
ALTER TABLE "judging_evaluation" ADD CONSTRAINT "judging_evaluation_entry_id_judging_entry_id_fk" FOREIGN KEY ("entry_id") REFERENCES "judging_entry"("id") ON DELETE CASCADE;
ALTER TABLE "judging_evaluation" ADD CONSTRAINT "judging_evaluation_challenge_fk" FOREIGN KEY ("challenge_id") REFERENCES "judging_challenge"("id") ON DELETE CASCADE;
ALTER TABLE "judging_evaluation" ADD CONSTRAINT "judging_evaluation_appointment_fk" FOREIGN KEY ("appointment_id") REFERENCES "judging_appointment"("id") ON DELETE SET NULL;
ALTER TABLE "judging_guest_session" ADD CONSTRAINT "judging_guest_session_link_id_judging_room_link_id_fk" FOREIGN KEY ("link_id") REFERENCES "judging_room_link"("id") ON DELETE CASCADE;
ALTER TABLE "judging_guest_session" ADD CONSTRAINT "judging_guest_session_room_id_judging_room_id_fk" FOREIGN KEY ("room_id") REFERENCES "judging_room"("id") ON DELETE CASCADE;
ALTER TABLE "judging_guest_session" ADD CONSTRAINT "judging_guest_session_hackathon_id_hackathon_id_fk" FOREIGN KEY ("hackathon_id") REFERENCES "hackathon"("id") ON DELETE CASCADE;
ALTER TABLE "judging_guest_session" ADD CONSTRAINT "judging_guest_session_judge_id_judging_judge_id_fk" FOREIGN KEY ("judge_id") REFERENCES "judging_judge"("id") ON DELETE SET NULL;
ALTER TABLE "judging_guest_session" ADD CONSTRAINT "judging_guest_session_user_id_user_id_fkey" FOREIGN KEY ("user_id") REFERENCES "user"("id") ON DELETE SET NULL;
ALTER TABLE "judging_guest_session" ADD CONSTRAINT "judging_guest_session_admitted_by_id_user_id_fkey" FOREIGN KEY ("admitted_by_id") REFERENCES "user"("id") ON DELETE SET NULL;
ALTER TABLE "judging_judge" ADD CONSTRAINT "judging_judge_hackathon_id_hackathon_id_fk" FOREIGN KEY ("hackathon_id") REFERENCES "hackathon"("id") ON DELETE CASCADE;
ALTER TABLE "judging_judge" ADD CONSTRAINT "judging_judge_user_id_user_id_fk" FOREIGN KEY ("user_id") REFERENCES "user"("id") ON DELETE CASCADE;
ALTER TABLE "judging_placement" ADD CONSTRAINT "judging_placement_hackathon_id_hackathon_id_fk" FOREIGN KEY ("hackathon_id") REFERENCES "hackathon"("id") ON DELETE CASCADE;
ALTER TABLE "judging_placement" ADD CONSTRAINT "judging_placement_entry_id_judging_entry_id_fk" FOREIGN KEY ("entry_id") REFERENCES "judging_entry"("id") ON DELETE CASCADE;
ALTER TABLE "judging_presence" ADD CONSTRAINT "judging_presence_judge_id_judging_judge_id_fk" FOREIGN KEY ("judge_id") REFERENCES "judging_judge"("id") ON DELETE CASCADE;
ALTER TABLE "judging_presence" ADD CONSTRAINT "judging_presence_room_id_judging_room_id_fk" FOREIGN KEY ("room_id") REFERENCES "judging_room"("id") ON DELETE CASCADE;
ALTER TABLE "judging_presence" ADD CONSTRAINT "judging_presence_hackathon_id_hackathon_id_fk" FOREIGN KEY ("hackathon_id") REFERENCES "hackathon"("id") ON DELETE CASCADE;
ALTER TABLE "judging_repo_check" ADD CONSTRAINT "judging_repo_check_entry_id_judging_entry_id_fk" FOREIGN KEY ("entry_id") REFERENCES "judging_entry"("id") ON DELETE CASCADE;
ALTER TABLE "judging_repo_check" ADD CONSTRAINT "judging_repo_check_hackathon_id_hackathon_id_fk" FOREIGN KEY ("hackathon_id") REFERENCES "hackathon"("id") ON DELETE CASCADE;
ALTER TABLE "judging_repo_check" ADD CONSTRAINT "judging_repo_check_decided_by_id_user_id_fk" FOREIGN KEY ("decided_by_id") REFERENCES "user"("id") ON DELETE SET NULL;
ALTER TABLE "judging_room_link" ADD CONSTRAINT "judging_room_link_room_id_judging_room_id_fk" FOREIGN KEY ("room_id") REFERENCES "judging_room"("id") ON DELETE CASCADE;
ALTER TABLE "judging_room_link" ADD CONSTRAINT "judging_room_link_hackathon_id_hackathon_id_fk" FOREIGN KEY ("hackathon_id") REFERENCES "hackathon"("id") ON DELETE CASCADE;
ALTER TABLE "judging_room_link" ADD CONSTRAINT "judging_room_link_created_by_id_user_id_fk" FOREIGN KEY ("created_by_id") REFERENCES "user"("id") ON DELETE SET NULL;
ALTER TABLE "judging_room_link" ADD CONSTRAINT "judging_room_link_revoked_by_id_user_id_fk" FOREIGN KEY ("revoked_by_id") REFERENCES "user"("id") ON DELETE SET NULL;
ALTER TABLE "judging_room" ADD CONSTRAINT "judging_room_hackathon_id_hackathon_id_fk" FOREIGN KEY ("hackathon_id") REFERENCES "hackathon"("id") ON DELETE CASCADE;
ALTER TABLE "judging_room" ADD CONSTRAINT "judging_room_challenge_id_judging_challenge_id_fk" FOREIGN KEY ("challenge_id") REFERENCES "judging_challenge"("id") ON DELETE CASCADE;
ALTER TABLE "judging_room" ADD CONSTRAINT "judging_room_building_id_judging_building_id_fk" FOREIGN KEY ("building_id") REFERENCES "judging_building"("id") ON DELETE SET NULL;
ALTER TABLE "judging_rubric_item" ADD CONSTRAINT "judging_rubric_item_hackathon_id_hackathon_id_fk" FOREIGN KEY ("hackathon_id") REFERENCES "hackathon"("id") ON DELETE CASCADE;
ALTER TABLE "judging_schedule" ADD CONSTRAINT "judging_schedule_hackathon_id_hackathon_id_fk" FOREIGN KEY ("hackathon_id") REFERENCES "hackathon"("id") ON DELETE CASCADE;
ALTER TABLE "judging_schedule" ADD CONSTRAINT "judging_schedule_created_by_id_user_id_fk" FOREIGN KEY ("created_by_id") REFERENCES "user"("id") ON DELETE SET NULL;
ALTER TABLE "hackathon_point_adjustment" ADD CONSTRAINT "hackathon_point_adjustment_hackathon_id_hackathon_id_fk" FOREIGN KEY ("hackathon_id") REFERENCES "hackathon"("id") ON DELETE CASCADE;
ALTER TABLE "hackathon_point_adjustment" ADD CONSTRAINT "hackathon_point_adjustment_actor_id_user_id_fk" FOREIGN KEY ("actor_id") REFERENCES "user"("id") ON DELETE SET NULL;
ALTER TABLE "hackathon_point_adjustment" ADD CONSTRAINT "point_adjustment_participant_fk" FOREIGN KEY ("participant_id") REFERENCES "hackathon_participant"("id") ON DELETE CASCADE;
ALTER TABLE "hackathon_store_item" ADD CONSTRAINT "hackathon_store_item_hackathon_id_hackathon_id_fk" FOREIGN KEY ("hackathon_id") REFERENCES "hackathon"("id") ON DELETE CASCADE;
ALTER TABLE "hackathon_store_purchase" ADD CONSTRAINT "hackathon_store_purchase_hackathon_id_hackathon_id_fk" FOREIGN KEY ("hackathon_id") REFERENCES "hackathon"("id") ON DELETE CASCADE;
ALTER TABLE "hackathon_store_purchase" ADD CONSTRAINT "hackathon_store_purchase_actor_id_user_id_fk" FOREIGN KEY ("actor_id") REFERENCES "user"("id") ON DELETE SET NULL;
ALTER TABLE "hackathon_store_purchase" ADD CONSTRAINT "hackathon_store_purchase_voided_by_id_user_id_fk" FOREIGN KEY ("voided_by_id") REFERENCES "user"("id") ON DELETE SET NULL;
ALTER TABLE "hackathon_store_purchase" ADD CONSTRAINT "store_purchase_participant_fk" FOREIGN KEY ("participant_id") REFERENCES "hackathon_participant"("id") ON DELETE SET NULL;
ALTER TABLE "hackathon_store_purchase" ADD CONSTRAINT "store_purchase_item_fk" FOREIGN KEY ("item_id") REFERENCES "hackathon_store_item"("id") ON DELETE SET NULL;
ALTER TABLE "initiative_application" ADD CONSTRAINT "initiative_application_initiative_id_initiative_id_fk" FOREIGN KEY ("initiative_id") REFERENCES "initiative"("id") ON DELETE CASCADE;
ALTER TABLE "initiative_application" ADD CONSTRAINT "initiative_application_user_id_user_id_fk" FOREIGN KEY ("user_id") REFERENCES "user"("id") ON DELETE CASCADE;
ALTER TABLE "initiative_application" ADD CONSTRAINT "initiative_application_decided_by_id_user_id_fk" FOREIGN KEY ("decided_by_id") REFERENCES "user"("id") ON DELETE SET NULL;
ALTER TABLE "initiative" ADD CONSTRAINT "initiative_leader_user_id_user_id_fk" FOREIGN KEY ("leader_user_id") REFERENCES "user"("id") ON DELETE CASCADE;
ALTER TABLE "initiative" ADD CONSTRAINT "initiative_reviewed_by_id_user_id_fk" FOREIGN KEY ("reviewed_by_id") REFERENCES "user"("id") ON DELETE SET NULL;
ALTER TABLE "project_leader" ADD CONSTRAINT "project_leader_user_id_user_id_fk" FOREIGN KEY ("user_id") REFERENCES "user"("id") ON DELETE CASCADE;
ALTER TABLE "project_leader" ADD CONSTRAINT "project_leader_appointed_by_user_id_fk" FOREIGN KEY ("appointed_by") REFERENCES "user"("id") ON DELETE SET NULL;
ALTER TABLE "club_project" ADD CONSTRAINT "club_project_initiative_id_initiative_id_fk" FOREIGN KEY ("initiative_id") REFERENCES "initiative"("id") ON DELETE SET NULL;
ALTER TABLE "subteam_application" ADD CONSTRAINT "subteam_application_subteam_id_subteam_id_fk" FOREIGN KEY ("subteam_id") REFERENCES "subteam"("id") ON DELETE CASCADE;
ALTER TABLE "subteam_application" ADD CONSTRAINT "subteam_application_user_id_user_id_fk" FOREIGN KEY ("user_id") REFERENCES "user"("id") ON DELETE CASCADE;
ALTER TABLE "subteam_application" ADD CONSTRAINT "subteam_application_decided_by_id_user_id_fk" FOREIGN KEY ("decided_by_id") REFERENCES "user"("id") ON DELETE SET NULL;
ALTER TABLE "subteam" ADD CONSTRAINT "subteam_created_by_id_user_id_fk" FOREIGN KEY ("created_by_id") REFERENCES "user"("id") ON DELETE SET NULL;
ALTER TABLE "stripe_payment" ADD CONSTRAINT "stripe_payment_linked_user_id_user_id_fk" FOREIGN KEY ("linked_user_id") REFERENCES "user"("id") ON DELETE SET NULL;
ALTER TABLE "user_account_link" ADD CONSTRAINT "user_account_link_user_id_user_id_fk" FOREIGN KEY ("user_id") REFERENCES "user"("id") ON DELETE CASCADE;
ALTER TABLE "user_account_link" ADD CONSTRAINT "user_account_link_stripe_payment_id_stripe_payment_id_fk" FOREIGN KEY ("stripe_payment_id") REFERENCES "stripe_payment"("id") ON DELETE CASCADE;
ALTER TABLE "hackathon_volunteer_application" ADD CONSTRAINT "hackathon_volunteer_application_user_id_user_id_fkey" FOREIGN KEY ("user_id") REFERENCES "user"("id") ON DELETE CASCADE;
ALTER TABLE "hackathon_volunteer_application" ADD CONSTRAINT "hackathon_volunteer_application_hackathon_id_hackathon_id_fkey" FOREIGN KEY ("hackathon_id") REFERENCES "hackathon"("id") ON DELETE CASCADE;
ALTER TABLE "hackathon_volunteer_application" ADD CONSTRAINT "hackathon_volunteer_application_reviewed_by_id_user_id_fkey" FOREIGN KEY ("reviewed_by_id") REFERENCES "user"("id") ON DELETE SET NULL;
ALTER TABLE "hackathon_volunteer_application" ADD CONSTRAINT "hackathon_volunteer_application_checked_in_by_id_user_id_fkey" FOREIGN KEY ("checked_in_by_id") REFERENCES "user"("id") ON DELETE SET NULL;
