export function deploymentReturnPath(value) {
  if (typeof value !== 'string') return ''
  const path = value.split(/[?#]/, 1)[0]
  return /^\/(?:projects\/\d+|applications(?:\/\d+)?)$/.test(path) ? value : ''
}
