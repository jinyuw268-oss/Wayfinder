/** 说明句收在句号上。已经以句号、问号或叹号结束的不再补。 */
export function endSentence(text: string): string {
  const body = text.trim()
  if (!body || /[。？！]$/.test(body)) return body
  return `${body}。`
}

/** 原因接在引导语后面。原因自己已经收句时不再补第二个句号。 */
export function withReason(lead: string, reason: string): string {
  const why = reason.trim()
  if (!why) return endSentence(lead)
  if (/[。？！]$/.test(why)) return `${lead}：${why}`
  return `${lead}：${why}。`
}
