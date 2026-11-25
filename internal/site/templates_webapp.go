package site

// The Web App template: a PHP site with nginx basic auth in front of every
// application path. The ACME challenge path stays outside auth so renewal
// works while the operator is locked out of the application.

import (
	"fmt"
	"strings"
)

func init() {
	Register(Template{ID: TemplatePHPWebApp, Version: 2, Render: renderPHPWebAppV2})
}

func renderPHPWebAppV2(d TemplateData) (string, error) {
	if err := checkV2(d); err != nil {
		return "", err
	}
	if !validTemplatePath(d.AuthFile) {
		return "", &Error{CodeName: "template_var_missing",
			Msg: "a webapp template needs an absolute htpasswd path"}
	}
	socket, err := phpSocket(d)
	if err != nil {
		return "", err
	}
	var b strings.Builder
	v2Header(&b, d)
	fmt.Fprintf(&b, "# Web App %s is protected by nginx basic auth.\n", d.ID)
	v2HTTPStart(&b, d)
	v2PHPBody(&b, d, socket, d.AuthFile, false)
	if d.TLS {
		b.WriteByte('\n')
		v2TLSStart(&b, d)
		v2PHPBody(&b, d, socket, d.AuthFile, true)
	}
	return b.String(), nil
}
