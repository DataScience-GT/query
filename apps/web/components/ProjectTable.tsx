import type { ClubProjectCard } from "@/lib/club-projects";
import { SiteLink } from "@/components/PublicPage/parts";
import { joinHref, joinLabel, STATUS_LABELS } from "@/lib/club-projects";

// `!` beats the touch rule in globals.css that lets links in cells shrink.
const PLAIN_LINK =
  "inline-flex min-h-11! min-w-11 items-center font-medium text-[#79C7C5] transition-colors hover:text-white";
const PILL_LINK =
  "bg-dsgt-teal inline-flex min-h-[46px]! items-center rounded-full px-[22px] font-semibold text-[#050505] transition-colors hover:bg-white";

const statusFlag = ({ status }: ClubProjectCard) =>
  status === "needs_lead" || status === "revived"
    ? STATUS_LABELS[status]
    : null;

/**
 * The club projects, as listed on /projects and the home page. A table from
 * 1000px up, stacked rows below. While applications are open, the first team
 * that is recruiting, or has no lead, is highlighted and moved to the top; the
 * rest keep their order. While they are closed nothing offers a way to join.
 */
export default function ProjectTable({
  projects,
  open,
  showLead = false,
}: {
  projects: ClubProjectCard[];
  open: boolean;
  showLead?: boolean;
}) {
  const featured = open
    ? projects.find(
        (p) =>
          p.status === "needs_lead" || /recruiting/i.test(p.capacityNote ?? ""),
      )
    : undefined;
  const rows = featured
    ? [featured, ...projects.filter((p) => p !== featured)]
    : projects;
  // Closed, the home page can have nothing to say about any team.
  const teamColumn = open || showLead || projects.some(statusFlag);

  return (
    <table className="max-nav:-mx-5 max-nav:block sm:max-nav:-mx-8 nav:mt-11 nav:w-full mt-8 text-left">
      <thead className="max-nav:hidden">
        <tr className="text-sm text-neutral-400">
          <th scope="col" className="pr-5 pb-3.5 pl-7 font-medium">
            Project
          </th>
          <th scope="col" className="pr-5 pb-3.5 font-medium">
            Built with
          </th>
          {teamColumn && (
            <th scope="col" className="pr-5 pb-3.5 font-medium">
              Team
            </th>
          )}
          <th scope="col">
            <span className="sr-only">Links</span>
          </th>
        </tr>
      </thead>
      <tbody className="max-nav:block">
        {rows.map((project) => {
          const hot = project === featured;
          const cellPad = hot ? "nav:py-[30px]" : "nav:py-[22px]";
          const flag = statusFlag(project);
          // A capacity note says who is wanted, so it waits for the opening.
          const note = open ? project.capacityNote : null;
          const canJoin = open && project.status !== "past";
          // An empty cell would still take its margin in the stacked layout.
          const teamCell =
            showLead || note || flag ? "max-nav:block" : "max-nav:hidden";
          const linkCell =
            canJoin || project.repoUrl ? "max-nav:block" : "max-nav:hidden";

          return (
            <tr
              key={project.id}
              className={`max-nav:block max-nav:px-5 sm:max-nav:px-8 border-b ${
                hot
                  ? "border-dsgt-teal max-nav:py-7 bg-[#0C2A2B]"
                  : "max-nav:py-[22px] nav:last:border-0 nav:hover:bg-[#0A1414] border-[#ADE1E5]/15"
              }`}
            >
              <td className={`max-nav:block nav:pr-5 nav:pl-7 ${cellPad}`}>
                <h3 className="text-[24px] leading-[1.1] font-semibold tracking-[-0.035em] text-white">
                  {project.name}
                </h3>
                <p className="mt-2 max-w-[440px] text-[15px] leading-[1.45] text-neutral-300">
                  {project.summary}
                </p>
              </td>
              <td
                className={`nav:w-[230px] nav:pr-5 font-mono text-[13px] leading-relaxed text-neutral-300 ${cellPad} ${
                  showLead ? "max-nav:mt-2.5 max-nav:block" : "max-nav:hidden"
                }`}
              >
                {project.tech.join(", ")}
              </td>
              {teamColumn && (
                <td
                  className={`max-nav:mt-2.5 nav:pr-5 text-sm ${teamCell} ${cellPad} ${
                    hot ? "font-medium text-white" : "text-neutral-400"
                  }`}
                >
                  {showLead && (
                    <span className="block">
                      {project.leadName
                        ? `Lead: ${project.leadName}`
                        : "Lead: open"}
                    </span>
                  )}
                  {note && <span className="block">{note}</span>}
                  {flag && <span className="block">{flag}</span>}
                </td>
              )}
              <td
                className={`nav:w-px nav:pr-7 ${linkCell} ${cellPad} ${
                  hot ? "max-nav:mt-5" : "max-nav:mt-2"
                }`}
              >
                <span className="nav:flex-nowrap nav:gap-x-5 flex flex-wrap items-center gap-x-6 whitespace-nowrap">
                  {canJoin && (
                    <SiteLink
                      href={joinHref(project)}
                      // The pill's padding, so every label starts at the same x.
                      className={
                        hot ? PILL_LINK : `${PLAIN_LINK} nav:px-[22px]`
                      }
                    >
                      {joinLabel(project)}
                    </SiteLink>
                  )}
                  {project.repoUrl && (
                    <a
                      href={project.repoUrl}
                      target="_blank"
                      rel="noopener noreferrer"
                      className={PLAIN_LINK}
                    >
                      Repo
                    </a>
                  )}
                </span>
              </td>
            </tr>
          );
        })}
      </tbody>
    </table>
  );
}
