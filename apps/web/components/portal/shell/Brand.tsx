import Image from "next/image";
import Link from "next/link";

import logo from "../../../assets/images/dsgt/apple-touch-icon.png";

export function Brand() {
  return (
    <Link
      href="/dashboard"
      className="flex min-h-11 items-center gap-2.5 justify-self-start text-xl font-bold tracking-[-0.04em] text-[var(--text-primary)] lg:text-[21px]"
    >
      <Image
        unoptimized
        src={logo}
        alt=""
        width={38}
        height={38}
        className="h-9 w-9 lg:h-[38px] lg:w-[38px]"
      />
      DS@GT
    </Link>
  );
}
