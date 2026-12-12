import {
  VOLUNTEER_AFFILIATIONS,
  VOLUNTEER_BLOCKS,
  VOLUNTEER_ONLINE_BLOCKS,
  VOLUNTEER_ROLES,
  VOLUNTEER_SHIRT_SIZES,
  VOLUNTEER_TOPICS,
} from "@/lib/db-constants";
import type { VolunteerAnswers } from "@/lib/db-constants";
import type { VolunteerServiceAnswers } from "@query/contract/gen/query/v1/volunteer_pb";

const ids = <T extends string>(
  list: readonly { id: T }[],
  values: readonly string[],
) =>
  values.filter((value): value is T => list.some((item) => item.id === value));

/**
 * An application's answers as the shared types read them. The server drops
 * every field its mode does not ask, so what is left is what the mode needs.
 */
export function volunteerAnswers(a: VolunteerServiceAnswers): VolunteerAnswers | null {
  const affiliation = VOLUNTEER_AFFILIATIONS.find(
    (item) => item.id === a.affiliation,
  )?.id;
  const shirtSize = VOLUNTEER_SHIRT_SIZES.find((size) => size === a.shirtSize);
  if (!affiliation) return null;
  const common = { affiliation, acknowledged: true } as const;
  const venue = shirtSize
    ? {
        availability: ids(VOLUNTEER_BLOCKS, a.availability),
        roles: ids(VOLUNTEER_ROLES, a.roles),
        experience: a.experience || undefined,
        shirtSize,
        dietary: a.dietary,
      }
    : null;
  const mentor = {
    topics: ids(VOLUNTEER_TOPICS, a.topics),
    topicOther: a.topicOther || undefined,
    onlineAvailability: ids(VOLUNTEER_ONLINE_BLOCKS, a.onlineAvailability),
    mentorExperience: a.mentorExperience,
  };
  switch (a.mode) {
    case "in_person":
      return (
        venue && { ...common, ...venue, mode: "in_person", phone: a.phone }
      );
    case "online":
      return {
        ...common,
        ...mentor,
        mode: "online",
        phone: a.phone || undefined,
      };
    case "both":
      return (
        venue && {
          ...common,
          ...venue,
          ...mentor,
          mode: "both",
          phone: a.phone,
        }
      );
    default:
      return null;
  }
}
