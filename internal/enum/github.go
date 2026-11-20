package enum

// GitHubAuth is how the program gets its GitHub token.
type GitHubAuth string

const AuthGH GitHubAuth = "gh" // token from the gh CLI
