package validate

import "testing"

func TestSnippetPaths(t *testing.T) {
	for _, s := range []string{
		"location / { try_files $uri $uri/ /index.php$is_args$args; }",
		"location / { try_files $uri $uri/ /index.php?$args; }",
		"location / { try_files ${uri}.html /static$uri /index.php?q=$uri&x=$arg_x; }",
		"location / { try_files $uri @app; } location @app { return 404; }",
		"location / { try_files $uri =404; }",
		"index index.php index.html /start.html;",
		"error_page 404 /404.html;",
		"error_page 404 = /index.php?$query_string;",
		"error_page 404 =301 https://example.com$request_uri;",
		"if (!-e $request_filename) { rewrite ^(.+)\\.(\\d+)\\.(php|js|css|png)$ $1.$3 last; }", // TYPO3
		"if (-f $document_root/maintenance.html) { return 503; }",
		"rewrite ^(/[^/]+)?(/wp-.*) $2 last;", // WordPress multisite
		"rewrite ^/old/(.*)$ /index.php?page=$1&$args break;",
		"rewrite ^/a/([a-z0-9-]+)$ /b/$1.html break;",
		"rewrite ^/(.*)$ https://example.com/$1;",
		"rewrite ^/(.*)$ /new/$1 permanent;",
		"rewrite ^ /app$uri break;",
		"return 301 https://example.com$request_uri;",
		"add_header X-Q $arg_q;", "set $mobile 1;",
		"rewrite ^/(.*)$ /$1.php last;", "rewrite ^/(.+?)/?$ /$1.html last;", `rewrite ^(/.*\.php) $1 last;`, "rewrite ^/([^/]+)/(.+)$ /$2/$1 last;",
		"rewrite ^/blog(.*)$ /news$1 last;", "location / { rewrite ^/(.*)$ /index.php/$1 last; }",
		"error_page 404 = @app; location @app { rewrite ^/old/(.*)$ /new/$1 last; }",
		"location ^~ /assets/ { rewrite ^/assets/([0-9]+)/([^/.]+)$ /$2 last; }",
		"location ~ ^/\\.\\./ { return 404; }",
		"location ~ (?<!/a)(?<=b)/c(?:d)(?=e)(?!f) { return 404; }",
	} {
		if err := NginxSnippet(s); err != nil {
			t.Errorf("refused %q: %v", s, err)
		}
	}
	for _, s := range []string{
		// chosen by the visitor
		"try_files /$arg_x =404;", "try_files /${arg_x} =404;", "try_files $ARG_x =404;", "try_files /$http_x =404;", "try_files /$cookie_x =404;",
		"try_files $request_uri =404;", "try_files $args =404;", "try_files /x?$args =404;", "try_files $uri$is_args$args =404;",
		"try_files $uri /$arg_x;", "try_files $uri /index.php$is_args$arg_x;", "try_files $uri /$arg_x$is_args$args;",
		"location ~ ^/x(.*)$ { try_files /$1 =404; }", "location ~ ^/x(?<f>.*)$ { try_files /$f =404; }",
		"index /$arg_x;", "index $uri;", "error_page 404 /$arg_x;", "error_page 404 = $request_uri;", "error_page 404 $arg_x;", "error_page 404 $scheme/$arg_x;",
		"rewrite ^ /$arg_x last;", "rewrite ^ /$http_x;", "rewrite ^ $request_uri break;", "rewrite ^ /index.php$is_args$args break;",
		"if (-f $arg_x) { return 200; }", "if (!-e $document_root/$arg_x) { return 200; }", "if ( -d /srv/sites/b ) { return 200; }",
		// chosen by the author
		"rewrite ^ /../../../b/app/public/wp-config.php break;", "rewrite ^ '/../x' last;", "location = /a/../../x { return 200; }",
		"set $d ..; try_files /$d/$d/x =404;", "set $d ..; rewrite ^ /$d/x break;", "set $d .; rewrite ^ /.$d/x last;",
		"rewrite ^/x([a-z]*)$ /.$1./x last;", "try_files /.\\./x =404;", "try_files $document_root/x =404;",
		// "last" is no help: named locations, ^~, .well-known and paths without a slash at the start get past the guards of the vhost
		`error_page 404 = @fb; location @fb { } rewrite "^/t/a(\.\.)/(.*)$" /$1/$2 last;`, `rewrite "^/t/a(\.\.)/(.*)$" /.well-known/acme-challenge/$1/$2 last;`,
		`rewrite ^/x(\.)/$ $1/ last;`, "try_files /.$uri =404;", "try_files $uri. =404;", `rewrite ^/([^/]+)-(\d+)$ /$1 last;`, `rewrite "^/(.{2})" /$1 last;`,
		"rewrite ^/a(b)?x$ /.$1/y last;", "rewrite ^/(.*?) /$1 last;", `rewrite "^/x/a(.{,3})$" /$1 last;`, `rewrite ^/a(\.)(\.)$ /$1$2/x last;`,
		"rewrite (?m)^/(.*)$ /$1 last;", "rewrite ^/a/(.*)$|^/b(.*)$ /$2 last;",
		// "/x../y" becomes "/../y"
		"location /x { rewrite ^/x(.*)$ /$1 break; }", "rewrite ^/x(.*)$ /$1;", "rewrite ^/x(.*)$ /$1/$1/$1/b/app/.env break;",
		"location ^~ /. { } rewrite ^/x(.*)$ /$1 last;", "location ^~/ { return 200; } rewrite ^/x(.*)$ /$1 last;",
		"rewrite ^/x(.*)$ /$1 last; location / { location ~ txt$ { return 200; } }",
		"if ($arg_x ~ (.*)) { rewrite ^ /$1 break; }", "rewrite ^/a(\\x2e+)/(a)$ /$1/x break;", "rewrite \"^/a(\\\\x2e+)/(a)$\" /$1/x break;",
		"rewrite ^/a([.-]+)$ /$1/x break;", "rewrite ^/a([+-0]+)$ /$1/x break;", "rewrite ^/(?:(a)|(.*))$ /$2 break;",
		`rewrite "^/(.)((?:[^.]*\1){2})$" /$2/$2/x break;`, `rewrite "^/(?:y((?:\10){2})y|()()()()()()()()a(.)b)+$" /$1/$1/x break;`,
		// the guards of the vhost
		"set $bcp_outside '';", "location / { set $BCP_outside /srv; }", "set $bcpc_shop on;",
		"set $http_origin '';", "location / { set $HTTP_Authorization ''; }", "set $upstream_http_set_cookie '';", "set $sent_http_x '';", "set $sent_trailer_x '';", "set $arg_a 1;", "set $cookie_a 1;",
		// a name would be a variable for all sites
		"location ~ (?<args>.*) { try_files $uri /index.php$is_args$args; }", "location ~ (?P<args>.*) { return 200; }", "location ~ (?'args'.*) { return 200; }",
		`location ~ "^/zz(?<http_authorization>q)?(?<bcp_nosniff>q)?$" { return 204; }`, `location ~ '^/(?\'host\'q)' { return 204; }`, "location ~^/(?<x>q) { return 204; }",
		"location ~* (?|(?<x>a)|(?<y>b)) { return 204; }", "location / { location ~ (?x)(?P<x>q) { return 204; } }", "location ~ ((?<",
		"if ($uri ~ (?<x>q)) { return 204; }", "if ($uri !~* \"(?'x'q)\") { return 204; }", "rewrite ^/(?<x>q)$ /a last;", `rewrite "^/(?P<x>[0-9]{2})$" /a last;`,
		"rewrite ^ /$ last;", "try_files /$0 =404;", "try_files \"/a\tb\" =404;",
	} {
		if NginxSnippet(s) == nil {
			t.Errorf("accepted %q", s)
		}
	}
}
