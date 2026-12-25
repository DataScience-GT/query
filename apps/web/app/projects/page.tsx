import type { Metadata } from "next";
import hacklyticsWhiteboard from "@/assets/images/photos/hacklytics-2025-whiteboard.jpg";
import ProjectTable from "@/components/ProjectTable";
import PublicPage from "@/components/PublicPage";
import {
  Block,
  ButtonLink,
  NextStep,
  TextLink,
} from "@/components/PublicPage/parts";
import { groupClubProjects, JOIN_HREF } from "@/lib/club-projects";
import { loadClubProjects } from "@/lib/club-projects.server";

import { CONTACT_EMAIL } from "@query/core";

export const metadata: Metadata = {
  title: "Projects",
  description:
    "Club projects DS members are building this term, and the past projects they shipped.",
  alternates: { canonical: "/projects" },
  openGraph: {
    title: "Projects | DS@GT",
    description:
      "Club projects DS members are building this term, and the past projects they shipped.",
  },
};

export const revalidate = 300;

export default async function ProjectsPage() {
  const projects = await loadClubProjects();

  const { current, past } = groupClubProjects(projects);
  const term = current.find((project) => project.term)?.term ?? "This term";

  return (
    <PublicPage
      title="Club projects"
      lede="What DS@GT members are building right now. Apply through the portal, or take one of the projects that still needs a lead."
      action={<ButtonLink href={JOIN_HREF}>Apply in the portal</ButtonLink>}
      photo={{
        src: hacklyticsWhiteboard,
        alt: "Two people sketching a project plan on a whiteboard at Hacklytics 2025",
        className: "object-[50%_30%]",
      }}
    >
      <Block id="current" title={term}>
        {current.length === 0 ? (
          <p className="text-neutral-300">
            The roster is being updated. Check back shortly, or email{" "}
            <a
              href={`mailto:${CONTACT_EMAIL}`}
              className="text-dsgt-teal inline-flex min-h-11 items-center transition-colors hover:text-white"
            >
              {CONTACT_EMAIL}
            </a>
            .
          </p>
        ) : (
          <ProjectTable projects={current} showLead />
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
                className="border-t border-[#ADE1E5]/15 py-6"
              >
                <h3 className="text-2xl leading-tight font-semibold tracking-tight text-white">
                  {project.name}
                </h3>
                {(project.leadName || project.capacityNote) && (
                  <p className="mt-2 text-sm text-neutral-400">
                    {[
                      project.leadName && `Lead: ${project.leadName}`,
                      project.capacityNote,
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
          Make a free account, then apply to a team. New to data science? Start
          with the bootcamp.
        </p>
        <ButtonLink href={JOIN_HREF}>Apply in the portal</ButtonLink>
        <TextLink href="/bootcamp">Join the bootcamp</TextLink>
      </NextStep>
    </PublicPage>
  );
}
