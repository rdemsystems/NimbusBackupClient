// The master key passphrase rule, as pbscommon.CheckMasterPassphrase
// (pbscommon/master_passphrase.go) has it: the page says what is wrong before
// the service is asked, and the service checks again. Keep the two the same;
// gui/master_passphrase_page_test.go checks the hint and the list against
// pbscommon's, masterPassphrase.test.mjs the cases of the Go test.

export const MASTER_PASSPHRASE_HINT = 'Use 12 or more characters (several random words work well), or at least 10 mixing uppercase and lowercase letters, numbers and symbols. Write it down and keep it with the master key.'

const COMMON = new Set([
  'password1234', 'password123!', 'password12345', 'password123456',
  'passw0rd1234', 'p@ssw0rd1234', 'p@ssword1234', 'password1!',
  'qwertyuiop', 'qwertyuiop1', 'qwertyuiop12', 'qwertyuiop123',
  'qwerty123456', '1q2w3e4r5t', '1q2w3e4r5t6y', '1qaz2wsx3edc',
  'zaq12wsxcde3', 'asdfghjkl1', 'iloveyou123', 'iloveyou1234',
  'letmein1234', 'welcome1234', 'welcome123!', 'football123',
  'baseball123', 'superman123', 'princess123', 'sunshine123',
  'administrator', 'changeme123', 'changeme1234', 'trustno1234',
  'masterkey123', 'backup123456', 'proxmox12345', 'monkey123456',
  'dragon123456', 'abc123456789', 'a1b2c3d4e5f6', 'aa12345678',
])

// masterPassphraseProblem is what is wrong with pass, as { key, text } (the
// translation key and the English), or null when it meets the rule. The
// dialog shows the hint under the field.
export function masterPassphraseProblem(pass) {
  const r = Array.from(pass || '')
  const n = r.length
  if (n < 10) return { key: 'mpTooShort', text: 'The passphrase is too short.' }
  if (n < 12) {
    let upper = false, lower = false, digit = false, symbol = false
    for (const c of r) {
      if (/\p{Lu}/u.test(c)) upper = true
      else if (/\p{Ll}/u.test(c)) lower = true
      else if (/\p{Nd}/u.test(c)) digit = true
      else symbol = true
    }
    if (!upper || !lower || !digit || !symbol) return { key: 'mpMixNeeded', text: 'A passphrase of 10 or 11 characters needs uppercase and lowercase letters, numbers and symbols.' }
  }
  if (r.every((c) => c === r[0])) return { key: 'mpRepeated', text: 'The passphrase is one character repeated.' }
  const codes = r.map((c) => c.toLowerCase().codePointAt(0))
  let up = true, down = true
  for (let i = 1; i < codes.length; i++) {
    up = up && codes[i] - codes[i - 1] === 1
    down = down && codes[i] - codes[i - 1] === -1
  }
  if (up || down) return { key: 'mpRun', text: 'The passphrase is a simple run of characters (such as 123456... or abcdef...).' }
  if (COMMON.has(pass.toLowerCase())) return { key: 'mpCommon', text: 'The passphrase is one of the most common passwords.' }
  return null
}
