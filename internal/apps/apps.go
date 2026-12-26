// Package apps describes what the panel installs into a new site. The API, the worker and the agent share it.
package apps

import (
	"fmt"
	"strings"
	"unicode"
)

type Cron struct {
	Name     string
	Schedule string
	Command  []string
	TimeoutS int64
	// OnDemand: no schedule, somebody presses Run.
	OnDemand bool
}

type App struct {
	ID, Name string
	// Kind and Docroot are fixed by the project template.
	Kind, Docroot string
	// Admin: it has a database, a title and an administrator.
	Admin bool
	// Login is the path of the sign-in page.
	Login string
	// Logins are the paths that its sign-in forms are sent to.
	Logins []string
	// Writable folders while the rest of the code is locked. Nil: the code stays open.
	Writable []string
	Snippet  string
	Cron     *Cron
	// MaxExecutionS is what its requests need at least. 0: the default of the panel.
	MaxExecutionS int
}

const frontControllerOnly = `# PHP runs only from the front controller, never from folders with uploads.
location ~ "^/(?!index\.php(?:/|$)).*\.php(?:/|$)" {
    return 404;
}
`

// The headers are what TYPO3 writes to fileadmin/.htaccess for Apache.
const typo3Snippet = frontControllerOnly + `location ~* "/_(?:recycler|temp)_/|\.(?:bak|conf|ini|log|sh|sql|sqlite|tsconfig|typoscript|ya?ml)$|/composer\.(?:json|lock)$" {
    return 404;
}
location ~* "^/fileadmin/.*\.svg$" {
    add_header Content-Security-Policy "default-src 'self'; script-src 'none'; style-src 'unsafe-inline'; object-src 'none'; sandbox;";
    add_header X-Content-Type-Options nosniff;
}
location ~* "^/fileadmin/.*\.pdf$" {
    add_header Content-Security-Policy "default-src 'self' 'unsafe-inline'; script-src 'none'; object-src 'self';";
    add_header X-Content-Type-Options nosniff;
}
location ~ "^/fileadmin/" {
    add_header Content-Security-Policy "default-src 'self'; script-src 'none'; style-src 'none'; object-src 'none'; sandbox;";
    add_header X-Content-Type-Options nosniff;
}
`

// The names are from web/.htaccess of Drupal.
const drupalSnippet = `# PHP runs only from these two files, never from folders with uploads.
location ~ "^/(?!(?:index|update)\.php(?:/|$)).*\.php(?:/|$)" {
    return 404;
}
location ~* "\.(?:bak|engine|inc|install|make|module|orig|po|profile|save|sh|sql|sw[op]|theme|twig|xtmpl|ya?ml)$|/(?:composer\.(?:json|lock)|web\.config)$" {
    return 404;
}
`

// All lists the apps. WordPress has an installer of its own, because it is no Composer project.
var All = []App{
	{
		ID: "typo3", Name: "TYPO3", Kind: "php", Docroot: "public", Admin: true, Login: "/typo3/", Logins: []string{"/typo3/login"}, Snippet: typo3Snippet, MaxExecutionS: 240,
		Writable: []string{"config", "var", "public/fileadmin", "public/typo3temp"},
		Cron:     &Cron{Name: "TYPO3 scheduler", Schedule: "*:0/15", Command: []string{"php", "vendor/bin/typo3", "scheduler:run"}, TimeoutS: 3600},
	},
	{
		ID: "drupal", Name: "Drupal", Kind: "php", Docroot: "web", Admin: true, Login: "/user/login", Logins: []string{"/user/login"}, Snippet: drupalSnippet,
		Writable: []string{"web/sites/default/files"},
		Cron:     &Cron{Name: "Drupal cron", Schedule: "hourly", Command: []string{"php", "vendor/bin/dr", "system:cron"}, TimeoutS: 3600},
	},
	{ID: "symfony", Name: "Symfony", Kind: "php", Docroot: "public", Snippet: frontControllerOnly, Writable: []string{"var"}},
	{
		ID: "astro", Name: "Astro", Kind: "static", Docroot: "dist",
		Cron: &Cron{Name: "Rebuild the site", Schedule: "daily", Command: []string{"npm", "run", "build"}, TimeoutS: 900, OnDemand: true},
	},
}

func Find(id string) (App, bool) {
	for _, a := range All {
		if a.ID == id {
			return a, true
		}
	}
	return App{}, false
}

// Constraint is the Composer version to install: the newest major version that runs with this PHP and that the setup of the
// agent was tested with. Read on 2026-12-24 at https://get.typo3.org/api/v1/major/, https://symfony.com/releases.json and
// https://repo.packagist.org/p2/drupal/core.json.
func Constraint(id, php string) (string, error) {
	var major, minor int
	if _, err := fmt.Sscanf(php, "%d.%d", &major, &minor); err != nil {
		return "", fmt.Errorf("choose a PHP version")
	}
	v := major*100 + minor
	switch id {
	case "typo3":
		if v >= 802 && v <= 805 {
			return "^14", nil
		}
		return "", fmt.Errorf("TYPO3 14 needs PHP 8.2 to 8.5, not %s", php)
	case "drupal":
		if v >= 805 {
			return "^12", nil
		}
		if v >= 803 {
			return "^11", nil
		}
		return "", fmt.Errorf("Drupal 11 needs PHP 8.3 or newer and Drupal 12 PHP 8.5, not %s", php) //nolint:staticcheck // a name
	case "symfony":
		if v >= 804 {
			return "^8", nil
		}
		if v >= 802 {
			return "^7.4", nil
		}
		return "", fmt.Errorf("Symfony 7.4 needs PHP 8.2 or newer and Symfony 8 PHP 8.4, not %s", php) //nolint:staticcheck // a name
	}
	return "", fmt.Errorf("%s is no Composer project", id)
}

// CheckAdmin adds the rules of the app to those that hold for all of them.
func CheckAdmin(id, user, password string) (field string, err error) {
	if id != "typo3" {
		return "", nil
	}
	if len(user) > 50 || strings.ToLower(user) != user {
		return "admin_user", fmt.Errorf("user names of TYPO3 are lowercase and have at most 50 characters")
	}
	var upper, lower, digit, special bool
	for _, r := range password {
		switch {
		case unicode.IsUpper(r):
			upper = true
		case unicode.IsLower(r):
			lower = true
		case unicode.IsDigit(r):
			digit = true
		default:
			special = true
		}
	}
	if !upper || !lower || !digit || !special {
		return "admin_password", fmt.Errorf("TYPO3 wants an uppercase and a lowercase letter, a digit and a special character")
	}
	return "", nil
}
