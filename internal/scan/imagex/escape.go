package imagex

import "net/url"

func urlQueryEscape(s string) string { return url.QueryEscape(s) }
