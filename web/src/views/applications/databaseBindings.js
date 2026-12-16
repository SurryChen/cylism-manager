export function databaseBindingKeys(binding) {
  const suffixes = ['HOST', 'PORT', 'NAME', 'USER', 'PASSWORD']
  if (binding.tls) suffixes.push('TLS')
  return suffixes.map(suffix => `${binding.prefix}_${suffix}`)
}
