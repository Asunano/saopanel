// A generated password only helps if the target server accepts it. Both engines
// have a policy of their own (MariaDB 8+ chars with mixed classes by default),
// so this guarantees one character from every class instead of hoping for it.
const CLASSES = [/[A-Z]/, /[a-z]/, /[0-9]/, /[^A-Za-z0-9]/]
const ALPHABET = 'ABCDEFGHJKLMNPQRSTUVWXYZabcdefghijkmnopqrstuvwxyz23456789!@#$%^&*-_=+'

/** randomPassword returns `length` characters, at least one from each class. */
export function randomPassword(length = 20): string {
  const size = Math.max(4, Math.trunc(length))
  // 251 % 60 leaves 11 bytes unused; rejecting them keeps the distribution flat.
  const limit = 256 - (256 % ALPHABET.length)
  const bytes = new Uint8Array(size)
  let password = ''
  while (password.length < size || CLASSES.some((re) => !re.test(password))) {
    password = ''
    crypto.getRandomValues(bytes)
    for (const byte of bytes) {
      if (byte < limit && password.length < size) password += ALPHABET[byte % ALPHABET.length]
    }
  }
  return password
}
