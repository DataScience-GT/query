# New semester checklist

For club officers. A new semester needs no code change. One thing waits for you: [new club projects](#club-projects-open-when-you-say-so).

## What happens by itself

The portal changes semester on two fixed dates, at midnight Atlanta time:

- Spring starts on January 5.
- Fall starts on July 25.

So January 1 to 4 still counts as last fall, and summer up to July 24 still counts as spring.

- **Fall** is the bootcamp taught in person.
- **Spring** is that fall's recordings and notebooks. One week opens on January 5 and one more every seven days.

On each of those dates:

- The bootcamp that members can add becomes the new semester's. Each member adds it again, for free. A member who added the fall adds nothing in spring, because they already have every week.
- The public [bootcamp page](https://datasciencegt.org/bootcamp) shows the fall's sessions. In spring it says it is the fall's recordings and shows the syllabus.
- Staff numbers that say "this semester" start counting the new one.

Memberships never reset at a new semester. Each lasts a year from when the person joined or renewed. Files, recordings, attendance and past semesters stay. A member keeps last semester's bootcamp files until they add the new semester's.

## Club projects open when you say so

The next semester's projects stay hidden until an admin opens them with one button on the Semester page: **Open Spring 2027 projects** (or whichever semester is coming). The button moves on to the next semester 45 days before it starts, from about November 21 for spring and June 10 for fall.

Until you press it:

- The website leaves out the cards marked for that semester and shows no apply or lead links. Cards already listed stay.
- The portal lists no projects to join and takes no new applications. Leaders can still prepare theirs. Applications already sent are kept.

A card for a semester that nobody opened stays off the website, even after that semester begins. By then the button has moved on and cannot open it.

Before you press it:

1. Add that semester's cards under **Projects on the website** on the Club projects page, with the semester written like `Spring 2027`.
2. Mark finished cards `past`.

The website catches up within about 10 minutes. You need a staff role.

## What to do

Open **Semester** in the portal (`/admin/semester`). It shows when the next semester starts and where each step stands. For the first 45 days of a semester, it still shows that semester's checklist. The admin home also reminds you 30 days before a start date.

Do these before the start date. You need a staff role (`super_admin`, `admin` or `moderator`).

### Before fall (July 25)

In this order:

1. **Copy the bootcamp weeks.** On the Semester page, press **Copy 8 weeks from ...** (the number is however many last semester had). You get the same week numbers and titles as drafts, with no files, recordings or dates. Fix any titles on the Bootcamp page. The button shows only while the semester has no weeks.
2. **Set the session dates.** Follow the Semester page's link to the Bootcamp page, which picks the new semester under **Term**. Give each week a date and room.
3. **Add materials and publish.** Upload each week's ZIP files and publish the week when it is ready. This can happen week by week during the semester. Members see only published weeks.

The public bootcamp page lists the new dates only once fall starts.

### Before spring (January 5)

There is nothing to copy and there are no dates to set. **Make sure each fall week has its recording link and is published.** The Semester page counts both, and its link opens the fall on the Bootcamp page. A draft week does not show in spring. A week you publish later shows at once if its opening day has passed.

### Before either one

1. **Open the subteams** that are taking applications, on the Subteams page.
2. **Answer project proposals** on the Club projects page.
3. **Open the semester's projects** on the Semester page, once they are ready.
4. **Archive last semester's finished projects** on the Projects you lead page (staff see every project). A person may apply to two projects, and a pending or accepted application on an unarchived project still counts.
5. **Update staff roles** on the Staff and roles page. Add new officers and end the roles of people who have left. Only a super admin can change roles other than volunteer.

## How to undo

- Copied weeks: delete the drafts on the Bootcamp page. If you gave a week a date, clear the date first, then delete the week. Deleting a week does not remove its session.
- Opened projects: press **Hide again** on the Semester page. Applications already sent are kept.
- A published week: set it back to draft. For a fall week, this hides it from spring too.
- A wrong date or room: edit the week. Clearing the date takes the session off the schedule and keeps its check-ins.
- A staff role: add it back on the Staff and roles page.

The portal cannot start the semester change early or put it off. Both dates are in [`apps/api/internal/membership/terms.go`](../apps/api/internal/membership/terms.go). To change them, open a pull request that updates `terms_test.go` too.

## Once a year

Each new board should update these:

- **Executive board page** (`/team`): edit `apps/web/app/team/page.tsx`, photos included.
- **History page** (`/history`): add the school year in `apps/web/app/history/page.tsx`.
- **Staff roles** (`/admin/staff`): give the new president `super_admin` before the old one steps down.
