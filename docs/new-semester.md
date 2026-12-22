# New semester checklist

For club officers. Moving the club to a new semester needs no code change.

## What happens by itself

The portal changes semester on two fixed dates, at midnight Atlanta time:

- Spring starts on January 5.
- Fall starts on July 25.

So January 1 to 4 still counts as last fall, and summer up to July 24 still counts as spring. Nobody has to press anything.

On that day:

- The bootcamp that members can add becomes the new semester's. Nobody is carried over: each member adds it again, for free.
- The public [bootcamp page](https://datasciencegt.org/bootcamp) shows the new semester's sessions.
- Staff numbers that say "this semester" start counting the new one.

Memberships never reset at a new semester: each lasts a year from when the person joined or renewed. Files, recordings, attendance and past semesters stay. A member keeps last semester's bootcamp files until they add the new semester's.

## What to do

Open **Semester** in the portal (`/admin/semester`, under Admin in the sidebar). It shows when the next semester starts and where each step stands. The admin home also reminds you 30 days before.

Do these before the start date, in this order. You need a staff role (`super_admin`, `admin` or `moderator`).

1. **Copy the bootcamp weeks.** On the Semester page, press "Copy 9 weeks from ..." (the number is however many last semester had). You get the same week numbers and titles as drafts, with no files, recordings or dates. Fix any titles on the Bootcamp page. The button shows only while the semester has no weeks.
2. **Set the session dates.** On the Bootcamp page, with the new semester picked under Term (the Semester page's link picks it for you), edit each week and give it a date and room.
3. **Add materials and publish.** Upload each week's ZIP files and publish the week when it is ready. This can happen week by week during the semester. Members see only published weeks.
4. **Open the subteams** that are taking applications, on the Subteams page.
5. **Answer project proposals** on the Club projects page.
6. **Update staff roles** on the Staff and roles page: add new officers and end the roles of people who have left. Only a super admin can change roles other than volunteer.

The public bootcamp page lists the new dates only once the new semester starts.

## How to undo

- Copied weeks: delete the drafts on the Bootcamp page. If you gave a week a date, clear the date first, then delete the week.
- A published week: set it back to draft.
- A wrong date or room: edit the week. Clearing the date takes the session off the schedule and keeps its check-ins.
- A staff role: add it back on the Staff and roles page.

The semester change itself cannot be started early or put off from the portal. If the club ever needs other dates, both are in one Go file, [`apps/api/internal/membership/terms.go`](../apps/api/internal/membership/terms.go). Change them in a pull request, with the dates in `terms_test.go` beside it.

## Once a year

These are not tied to a semester, but each new board should do them:

- **Executive board page** (`/team`): a code change to `apps/web/app/team/page.tsx`, photos included.
- **History page** (`/history`): add the school year in `apps/web/app/history/page.tsx`.
- **Staff roles** (`/admin/staff`): give the new president `super_admin` before the old one steps down.
