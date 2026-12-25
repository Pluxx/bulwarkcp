package siteops

import (
	"os"
	"strings"
	"testing"

	"bulwarkcp/internal/agent/ops"
)

func TestScan(t *testing.T) {
	bad := map[string]string{
		"eval.php":                      `<?php @eval(base64_decode("aGk="));`,
		"comment.php":                   `<?php /* x */ eval /**/ ( gzinflate(base64_decode('x')));`,
		"request.php":                   `<?php system($_GET['cmd']); ?>`,
		"string.php":                    `<?php passthru("ping {$_POST['x']}");`,
		"backtick.php":                  "<?= `$_REQUEST[c]`; ?>",
		"variable.php":                  `<?php $c = $_GET["c"]; if ($c) { shell_exec($c . " 2>&1"); }`,
		"decoded.php":                   `<?php $p = base64_decode($_COOKIE['p']); $a = 1; eval($p);`,
		"call.php":                      `<?php $_GET['f']($_GET['a']);`,
		"tiny.php":                      `<?php $f = 'sys'.'tem'; $f($_POST[0]);`,
		"map.php":                       `<?php array_map('assert', (array)$_REQUEST['x']);`,
		"include.php":                   `<?php include 'php://input';`,
		"hidden.php":                    `<?php ${"\x47\x4c\x4f\x42"}['a'] = 1;`,
		"blob.php":                      `<?php $x = '` + strings.Repeat("QUJD", 600) + `'; eval(f($x));`,
		"heredoc.php":                   "<?php $a = <<<X\nit's\nX;\nsystem($_GET[1]);",
		"short.php":                     `<? eval($_POST['x']) ?>`,
		"photo.jpg":                     "\xff\xd8\xff<?php echo 1;",
		".user.ini":                     "auto_prepend_file = /tmp/x.php",
		"wp-content/uploads/2024/a.php": `<?php echo 1;`,
		"logo.png.php":                  `<?php echo 1;`,
	}
	good := map[string]string{
		"silence/wp-content/uploads/index.php": "<?php\n// Silence is golden.",
		"text.php":                             `<?php echo "Never use eval(base64_decode(...)) or system(\$_GET['x'])"; // eval(base64_decode('x'))`,
		"doc.php":                              "<?php\n/** $_GET['a'](b) system($_GET['x']) */\nfunction f() {}",
		"html.php":                             `<p>system($_GET['x'])</p><?php echo htmlspecialchars($_GET['x']); ?>`,
		"method.php":                           `<?php $pdo->exec($_POST['q']); Runner::system($_GET['x']); curl_exec($c);`,
		"escaped.php":                          `<?php exec('id ' . escapeshellarg($_GET['x']));`,
		"twig.php":                             `<?php $content = file_get_contents($f); eval('?>' . $content);`,
		"sql.php":                              "<?php $q = \"SELECT `a` FROM b WHERE c = {$_GET['x']}\";",
		"photo2.jpg":                           "\xff\xd8\xff<?xpacket begin?> <?= ",
		"waf/.user.ini":                        "auto_prepend_file = '/srv/sites/a/app/wordfence-waf.php'",
		"attr.php":                             "<?php\n#[Attr]\nclass A {}",
	}
	root, dir := app(t)
	for name, text := range bad {
		put(t, dir+"/bad/"+name, text)
	}
	put(t, dir+"/bad/suid", "x")
	if err := os.Chmod(dir+"/bad/suid", 0o755|os.ModeSetuid); err != nil {
		t.Fatal(err)
	}
	link(t, "/etc/passwd", dir+"/bad/outside")
	for name, text := range good {
		put(t, dir+"/good/"+name, text)
	}
	link(t, dir+"/good", dir+"/good/inside")
	out, err := Scan(ctx, root, ops.SiteScanIn{})
	if err != nil {
		t.Fatal(err)
	}
	all := "\n" + strings.Join(out.Findings, "\n")
	for name := range bad {
		if !strings.Contains(all, "\nbad/"+name+": ") {
			t.Errorf("missed %s", name)
		}
	}
	for _, name := range []string{"suid", "outside"} {
		if !strings.Contains(all, "\nbad/"+name+": ") {
			t.Errorf("missed %s", name)
		}
	}
	for _, f := range out.Findings {
		if strings.HasPrefix(f, "good/") {
			t.Errorf("false alarm: %s", f)
		}
	}
}

func FuzzReducePHP(f *testing.F) {
	f.Add("<?php $a = <<<'X'\nX; `a` \"$b\" /* */ ?> <?= 1")
	f.Fuzz(func(_ *testing.T, s string) { suspiciousCode(reducePHP(s)) })
}
