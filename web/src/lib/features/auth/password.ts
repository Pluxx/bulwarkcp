// The same rule as allowedPassword in internal/auth/password.go, which decides.
export const allowedPassword = (password: string) => [...password].length >= 12 && [/\p{Ll}/u, /\p{Lu}/u, /\p{Nd}/u, /[\p{P}\p{S}]/u].every((kind) => kind.test(password));
