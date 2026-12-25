const TEAL = "#00A8A8";
const TINT = "#79C7C5";
const WHITE = "#fff";
const INK = "#050505";

type Point = [x: number, y: number];

const dots = (points: Point[], r: number, fill: string) =>
  points.map(([x, y]) => (
    <circle key={`${x}-${y}`} cx={x} cy={y} r={r} fill={fill} />
  ));

const line = (d: string, stroke: string, width: number, opacity?: number) => (
  <path
    d={d}
    fill="none"
    stroke={stroke}
    strokeWidth={width}
    strokeLinecap="round"
    strokeLinejoin="round"
    opacity={opacity}
  />
);

const INPUTS: Point[] = [[8, 28], [8, 60], [8, 92]];
const HIDDEN: Point[] = [[56, 14], [56, 45], [56, 76], [56, 107]];
const OUTPUTS: Point[] = [[104, 42], [104, 78]];

const edges = (from: Point[], to: Point[]) =>
  from.flatMap((a) => to.map((b) => `M${a}L${b}`)).join("");

/** One drawing per bootcamp week; weeks 7 and 8 share the project one. */
const ART = [
  // Scattered values pulled into a table.
  <>
    {[[4, 20, -14], [22, 62, 20], [6, 96, 8], [34, 34, 30], [38, 88, -22]].map(
      ([x = 0, y = 0, turn = 0]) => (
        <rect
          key={`${x}-${y}`}
          x={x}
          y={y}
          width="12"
          height="12"
          rx="3"
          fill={TINT}
          opacity=".55"
          transform={`rotate(${turn} ${x + 6} ${y + 6})`}
        />
      ),
    )}
    {[0, 1, 2, 3, 4].map((row) =>
      [0, 1, 2].map((column) => (
        <rect
          key={`${row}-${column}`}
          x={66 + column * 18}
          y={18 + row * 19}
          width="13"
          height="13"
          rx="3"
          fill={row ? TEAL : WHITE}
        />
      )),
    )}
  </>,
  <>
    {dots(
      [[8, 94], [22, 102], [30, 72], [44, 84], [54, 54], [68, 66], [76, 38], [92, 48], [102, 20]],
      4,
      TINT,
    )}
    {line("M2 108L112 18", TEAL, 3)}
  </>,
  <>
    {dots([[8, 108], [22, 108], [36, 108], [58, 108]], 4, TINT)}
    {dots([[52, 14], [74, 14], [90, 14], [106, 14]], 4, WHITE)}
    {line("M2 104C52 104 50 18 112 18", TEAL, 3)}
  </>,
  <>
    {line(
      "M56 18L28 60M56 18L84 60M28 60L12 102M28 60L44 102M84 60L70 102M84 60L102 102",
      TEAL,
      2,
    )}
    {dots([[56, 18]], 8, WHITE)}
    {dots([[28, 60], [84, 60]], 7, TEAL)}
    {dots([[12, 102], [44, 102], [70, 102], [102, 102]], 5.5, TINT)}
  </>,
  <>
    {dots([[14, 28], [26, 18], [30, 34], [18, 42], [38, 24]], 4.5, TEAL)}
    {dots([[82, 36], [94, 28], [100, 44], [88, 52], [106, 34]], 4.5, WHITE)}
    {dots([[42, 92], [54, 84], [60, 100], [48, 106], [68, 90]], 4.5, TINT)}
    <g fill="none" stroke={TEAL} strokeWidth="1.5" opacity=".7">
      <circle cx="25" cy="29" r="24" />
      <circle cx="94" cy="39" r="22" />
      <circle cx="55" cy="95" r="23" />
    </g>
  </>,
  <>
    {line(edges(INPUTS, HIDDEN) + edges(HIDDEN, OUTPUTS), TEAL, 1, 0.6)}
    {dots(INPUTS, 6, TINT)}
    {dots(HIDDEN, 6, TEAL)}
    {dots(OUTPUTS, 6, WHITE)}
  </>,
  // The project: a trend, a bar chart and a model.
  <>
    <rect y="3" width="164" height="113" rx="18" fill={TEAL} />
    <path
      d="M18 92C40 90 46 62 66 64S94 78 108 52S132 28 146 26V98H18Z"
      fill={INK}
      opacity=".16"
    />
    {line("M18 92C40 90 46 62 66 64S94 78 108 52S132 28 146 26", INK, 3.5)}
    {dots([[66, 64], [108, 52]], 5, INK)}
    {dots([[146, 26]], 7.5, WHITE)}
    <rect x="174" y="3" width="102" height="52" rx="16" fill="#0A2C2D" />
    {[14, 22, 18, 30, 34].map((height, i) => (
      <rect
        key={height}
        x={191 + i * 15}
        y={46 - height}
        width="9"
        height={height}
        rx="3"
        fill={i === 4 ? WHITE : TEAL}
      />
    ))}
    <rect x="174" y="64" width="102" height="52" rx="16" fill={TINT} />
    {line("M196 90L225 77M196 90L225 103M225 77L254 90M225 103L254 90", INK, 2)}
    {dots([[196, 90], [225, 77], [225, 103]], 5.5, INK)}
    {dots([[254, 90]], 7, WHITE)}
  </>,
];

export default function WeekArt({
  week,
  className,
}: {
  week: number;
  className?: string;
}) {
  const width = week < 7 ? 116 : 276;

  return (
    <svg
      aria-hidden="true"
      width={width}
      height={120}
      viewBox={`0 0 ${width} 120`}
      className={`overflow-visible ${className ?? ""}`}
    >
      {ART[Math.min(week, 7) - 1]}
    </svg>
  );
}
