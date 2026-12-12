// Package githubapp is the GitHub App side of `serve --all --github-app`: a
// webhook receiver for pull-request events, the App's own authentication (a
// signed JWT, then an installation token) and the check run that carries a
// pull request's verdict back to GitHub.
//
// The package knows nothing of the index. The caller supplies Analyze, which
// turns one pull request into a Result; the receiver only authenticates the
// delivery, calls it and reports what it returned.
//
// Credentials come only from files or the environment the owner provides
// (see Config); none is ever read from a request.
package githubapp
