export function Logo({ size = 26 }: { size?: number }) {
  return (
    <svg width={size} height={size} viewBox="0 0 32 32" aria-hidden="true" className="logo">
      <rect width="32" height="32" rx="7" className="logo-bg" />
      <path
        d="M8 12.5 16 8l8 4.5v8.5L16 25.5 8 21z"
        fill="none"
        stroke="#fff"
        strokeWidth="1.9"
        strokeLinejoin="round"
      />
      <path
        d="M12.2 18.8a5.4 5.4 0 0 1 7.6 0M9.8 16.2a8.8 8.8 0 0 1 12.4 0"
        fill="none"
        stroke="#5eead4"
        strokeWidth="1.9"
        strokeLinecap="round"
      />
      <circle cx="16" cy="21" r="2.1" className="logo-dot" />
    </svg>
  )
}
