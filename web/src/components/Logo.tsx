interface Props {
  size?: number
  /** 흰색 타일 위에 올릴지 여부 (어두운 배경용) */
  tile?: boolean
}

export default function Logo({ size = 40, tile = true }: Props) {
  const img = (
    <img
      src="/logo.png"
      alt="AI-MCMP 로고"
      style={{ width: tile ? Math.round(size * 0.75) : size, height: 'auto', display: 'block' }}
    />
  )
  if (!tile) return img
  return (
    <span className="logo-tile" style={{ width: size, height: size }}>
      {img}
    </span>
  )
}
