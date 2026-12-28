import type { Metadata } from "next";
import hacklyticsWhiteboard from "@/assets/images/photos/hacklytics-2025-whiteboard.jpg";
import ProjectTable from "@/components/ProjectTable";
import PublicPage from "@/components/PublicPage";
import {
  Block,
  ButtonLink,
  NextStep,
  TextLink,
  TYPE,
} from "@/components/PublicPage/parts";
import { groupClubProjects, JOIN_HREF } from "@/lib/club-projects";
import { loadClubProjects } from "@/lib/club-projects.server";
import { termLabel } from "@/lib/public-events";
import { SHARE } from "@/lib/share";

import { CONTACT_EMAIL } from "@query/core";

export const metadata: Metadata = {
  title: "Projects",
  description:
    "Club projects DS members are building this term, and the past projects they shipped.",
  alternates: { canonical: "/projects" },
  openGraph: {
    ...SHARE,
    title: "Projects | DS@GT",
    description:
      "Club projects DS members are building this term, and the past projects they shipped.",
  },
};

// Per request: a build cannot reach Go, so a prerendered copy would be empty.
export const dynamic = "force-dynamic";

export default async function ProjectsPage() {
  const { projects, term: seasonTerm, open } = await loadClubProjects();

  const { current, past } = groupClubProjects(projects);
  const season = termLabel(seasonTerm);
  // Once it opens, the new semester names the list, ahead of projects that
  // carried over.
  const named =
    current.find((project) => project.term === season) ??
    current.find((project) => project.term);
  const term = named?.term ?? "This term";

  return (
    <PublicPage
      title="Club projects"
      lede={
        open
          ? "What DS@GT members are building right now. Apply through the portal, or take one of the projects that still needs a lead."
          : `What DS@GT members are building. Applications reopen when ${season} projects open.`
      }
      action={
        open ? (
          <ButtonLink href={JOIN_HREF}>Apply in the portal</ButtonLink>
        ) : (
          <ButtonLink href="/bootcamp">Join the bootcamp</ButtonLink>
        )
      }
      photo={{
        src: hacklyticsWhiteboard,
        alt: "Two people sketching a project plan on a whiteboard at Hacklytics 2025",
        className: "object-[50%_30%]",
      }}
    >
      <Block id="current" title={term}>
        {current.length === 0 ? (
          <p className="text-neutral-300">
            {open
              ? "The roster is being updated. Check back shortly, or email"
              : `${season} projects are not listed yet. Questions? Email`}{" "}
            <a
              href={`mailto:${CONTACT_EMAIL}`}
              className="text-dsgt-teal inline-flex min-h-11 items-center transition-colors hover:text-white"
            >
              {CONTACT_EMAIL}
            </a>
            .
          </p>
        ) : (
          <ProjectTable projects={current} open={open} showLead />
        )}
      </Block>

      {past.length > 0 && (
        <Block
          id="past"
          title="Past"
          aside="Finished or retired. Kept here as an archive, not as something you can join today."
        >
          <ul className="grid md:grid-cols-2 md:gap-x-16">
            {past.map((project) => (
              <li
                key={project.id}
                className="border-t border-[#ADE1E5]/15 py-5"
              >
                <h3 className={TYPE.row}>{project.name}</h3>
                {(project.leadName || (open && project.capacityNote)) && (
                  <p className="mt-2 text-sm text-neutral-400">
                    {[
                      project.leadName && `Lead: ${project.leadName}`,
                      open && project.capacityNote,
                    ]
                      .filter(Boolean)
                      .join(" · ")}
                  </p>
                )}
                <p className="mt-2 text-base leading-normal text-neutral-300">
                  {project.summary}
                </p>
                {project.tech.length > 0 && (
                  <p className="mt-3 font-mono text-[13px] text-neutral-400">
                    {project.tech.join(", ")}
                  </p>
                )}
                {project.repoUrl && (
                  <a
                    href={project.repoUrl}
                    target="_blank"
                    rel="noopener noreferrer"
                    className="inline-flex min-h-11! min-w-11 items-center text-[15px] font-medium text-[#79C7C5] transition-colors hover:text-white"
                  >
                    Repo
                  </a>
                )}
              </li>
            ))}
          </ul>
        </Block>
      )}

      <NextStep title="Want in?">
        <p>
          {open
            ? "Make a free account, then apply to a team."
            : `Make a free account now, and apply to a team when ${season} projects open.`}{" "}
          New to data science? Start with the bootcamp.
        </p>
        <ButtonLink href={JOIN_HREF}>
          {open ? "Apply in the portal" : "Go to the portal"}
        </ButtonLink>
        <TextLink href="/bootcamp">Join the bootcamp</TextLink>
      </NextStep>
    </PublicPage>
  );
}
