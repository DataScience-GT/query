import { BinaryReader, WireType } from "@bufbuild/protobuf/wire";
import { ConnectError } from "@connectrpc/connect";

/**
 * Every message of the `buf.validate.Violations` detail of a failed call, in the
 * order Go wrote them. protovalidate writes one for a field that breaks a rule,
 * and `rpc.Invalid` writes one for a rule the schema cannot say.
 * (`Violations.violations` is field 1, `Violation.message` is field 3.)
 */
function violations(error: ConnectError): string[] {
  const messages: string[] = [];
  for (const detail of error.details) {
    if (!("type" in detail) || detail.type !== "buf.validate.Violations")
      continue;
    const list = new BinaryReader(detail.value);
    while (list.pos < list.len) {
      const [field, wire] = list.tag();
      if (field !== 1 || wire !== WireType.LengthDelimited) {
        list.skip(wire);
        continue;
      }
      const violation = new BinaryReader(list.bytes());
      while (violation.pos < violation.len) {
        const [name, kind] = violation.tag();
        if (name === 3 && kind === WireType.LengthDelimited) {
          messages.push(violation.string());
        } else {
          violation.skip(kind);
        }
      }
    }
  }
  return messages.filter((message) => message !== "");
}

/**
 * The sentence a user reads for a failed call. Go writes the text a caller may
 * see (`Refuse`, protovalidate's violations), so this shows it as written and not
 * as `ConnectError.message`, which is "[invalid_argument] ...".
 */
export function errorText(error: unknown): string {
  const failure = ConnectError.from(error);
  return violations(failure)[0] ?? failure.rawMessage;
}
