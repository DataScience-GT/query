-- +goose Up
-- The semesters whose club projects are open. A card naming a semester is on the
-- website only when that semester has a row, so a new one starts hidden until an
-- admin opens it. Expand-only.
CREATE TABLE "club_project_opening" (
	"term" text PRIMARY KEY,
	"opened_at" timestamp with time zone DEFAULT now() NOT NULL,
	"opened_by_id" text
);
ALTER TABLE "club_project_opening" ADD CONSTRAINT "club_project_opening_opened_by_id_user_id_fk" FOREIGN KEY ("opened_by_id") REFERENCES "user"("id") ON DELETE SET NULL;
-- The cards on the site today stay there: Fall 2026 and every earlier semester a
-- card names count as opened. Spring 2027 and later wait for an admin.
INSERT INTO "club_project_opening" ("term")
SELECT '2026-fall'
UNION
SELECT split_part("term", ' ', 2) || '-' || lower(split_part("term", ' ', 1))
FROM "club_project"
WHERE "term" ~ '^(Spring|Fall) [0-9]{4}$' AND right("term", 4) <= '2026'
ON CONFLICT DO NOTHING;

-- +goose Down
DROP TABLE "club_project_opening";
