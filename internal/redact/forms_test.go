package redact

import (
	"strings"
	"testing"
)

// Each line once reached a model with all or part of the password.
func TestPasswordForms(t *testing.T) {
	for _, in := range []string{
		`command: ["redis-server", "--requirepass", "Zq7hunter"]`,
		"command:\n  - redis-server\n  - --requirepass\n  - Zq7hunter",
		`command: ["mysql","-p","Zq7hunter"]`,
		`["redis-cli", "-a", "Zq7hunter", "ping"]`,
		`["mysqldump", "-pZq7hunter"]`,
		"requirepass Zq7hunter", "  masterauth Zq7hunter", "CONFIG SET requirepass Zq7hunter",
		"[\"password\"]=>\n  string(9) \"Zq7hunter\"", "[\"password\":protected]=>\n  string(9) \"Zq7hunter\"",
		"CREATE USER 'shop'@'localhost' IDENTIFIED BY 'Zq7hunter'", "ALTER USER x IDENTIFIED WITH mysql_native_password BY 'Zq7hunter';",
		"ALTER USER shop WITH PASSWORD 'Zq7hunter'", "ALTER ROLE shop PASSWORD 'Zq7hunter';", "CREATE ROLE a LOGIN ENCRYPTED PASSWORD 'Zq7hunter'",
		"SET PASSWORD FOR 'a'@'b' = PASSWORD('Zq7hunter')", "SET PASSWORD = 'Zq7hunter'",
		"INSERT INTO users (email, password) VALUES ('a', 'Zq7hunter')",
		"INSERT INTO `users` (`id`, `password_hash`, `n`) VALUES (1, 'Zq7hunter', 'a'), (2, 'Zq7hunter', 'b');",
		"UPDATE users SET password = MD5('Zq7hunter') WHERE id = 1",
		"mysqldump -uroot -p'Zq7hunter' shop", `mysql -uroot -p"Zq7hunter"`, "docker login -u bob -p Zq7hunter", "docker login registry.example.com -u bob -pZq7hunter",
		"htpasswd -b file admin Zq7hunter", "htpasswd -cbB /etc/nginx/.htpasswd admin Zq7hunter", "htpasswd -nb admin Zq7hunter",
		"wp config set DB_PASSWORD Zq7hunter", "wp config set AUTH_KEY 'Zq7hunter' --raw",
		"<password>Zq7hunter</password>", `<db:password type="x">Zq7hunter</db:password>`,
		"password\tZq7hunter", "password:\n  Zq7hunter", "db:\n  password: |\n    Zq7hunter\n    Zq7hunter\n  host: x",
		"define(\"AUTH_KEY\",\n 'Zq7hunter');", "'password' =>\n    'Zq7hunter',", "password：Zq7hunter", "password＝Zq7hunter",
		"DB_PASSWORD=my Zq7hunter pass", "export SMTP_PASSWORD=correct horse Zq7hunter", `--password-command "echo Zq7hunter"`, `restic --password-command 'echo Zq7hunter' snapshots`,
		"--password-command echo Zq7hunter",
		"Kennwort: Zq7hunter", "Passwort=Zq7hunter", "mot_de_passe=Zq7hunter", "contraseña=Zq7hunter", "senha: Zq7hunter",
		"'password' => env('DB_PASSWORD', 'Zq7hunter'),", `$p = ['password' => getenv('X') ?: 'Zq7hunter'];`, "const password = process.env.DB_PASSWORD || 'Zq7hunter'",
		"POSTGRES_PASSWORD: ${POSTGRES_PASSWORD:-Zq7hunter}", "'secret' => Hash::make('Zq7hunter'),",
	} {
		if got := Text(in); strings.Contains(got, "hunter") {
			t.Errorf("%q\n  gave %q", in, got)
		} else if again := Text(got); again != got {
			t.Errorf("%q: twice gives %q", got, again)
		}
	}
}

// What a person reads to find a fault must stay as it is.
func TestHarmlessStaysReadable(t *testing.T) {
	for _, s := range []string{
		// logs
		"2026/01/02 10:00:00 [error] 12#12: *3 connect() failed (111: Connection refused) while connecting to upstream",
		"FATAL:  password authentication failed for user \"shop\"", "[Warning] Access denied for user 'a'@'localhost' (using password: NO)",
		"Accepted publickey for deploy from 127.0.0.1 port 50022 ssh2", "sudo: deploy : TTY=pts/0 ; USER=root ; COMMAND=/usr/bin/systemctl reload nginx",
		"Password reset requested\nfor the user bob", "Reset password:\n  see the manual for details", "ERROR 1045 (28000): Access denied; password required",
		"INSERT INTO users (email, name) VALUES ('a', 'b')", "SELECT id, password FROM users WHERE id = 1", "ALTER TABLE users ADD password varchar(255)",
		"htpasswd: file /etc/x not found", "docker login succeeded", "redis: requirepass is not set", "wp config set WP_DEBUG true", "<label>Password</label>",
		// Compose
		"services:\n  db:\n    image: postgres:16\n    environment:\n      POSTGRES_PASSWORD: ${POSTGRES_PASSWORD}\n      POSTGRES_PASSWORD_FILE: /run/secrets/pg\n      POSTGRES_USER: ${DB_USER:-shop}\n    ports:\n      - \"127.0.0.1:5432:5432\"\n    volumes:\n      - data:/var/lib/postgresql/data\n    secrets:\n      - pg\nsecrets:\n  pg:\n    file: ./pg.txt\nvolumes:\n  data:",
		"  web:\n    command: [\"nginx\", \"-g\", \"daemon off;\"]\n    command2: [\"mysqld\", \"--port\", \"3306\"]\n    healthcheck:\n      test: [\"CMD\", \"mysqladmin\", \"ping\", \"-h\", \"localhost\"]",
		// nginx
		"server {\n    listen 443 ssl;\n    server_name shop.example.com;\n    ssl_certificate_key /etc/ssl/shop.key;\n    auth_basic \"Staff only\";\n    auth_basic_user_file /etc/nginx/.htpasswd;\n    location / { try_files $uri $uri/ /index.php?$query_string; }\n    location ~ \\.php$ { fastcgi_pass unix:/run/php/x.sock; fastcgi_param SCRIPT_FILENAME $document_root$fastcgi_script_name; }\n    proxy_set_header Host $host;\n}",
		// PHP
		"'password' => env('DB_PASSWORD'),", "'password' => $password,", "$password = $request->input('password');", "if ($user->password === null) {\n    return;\n}",
		"$rules = [\n    'password' => ['required', 'min:8'],\n];", "public function setPassword(string $password): void", "array(1) {\n  [\"name\"]=>\n  string(3) \"bob\"\n}",
	} {
		if got := Text(s); got != s {
			t.Errorf("%q\n  became %q", s, got)
		}
	}
}
