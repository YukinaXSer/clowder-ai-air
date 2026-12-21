package updater

import (
	"strconv"
	"strings"
)

// hasLowMandatoryLabel reports whether a Windows SDDL string carries a SACL
// Mandatory Label (ML) ACE with an integrity level strictly below Medium (0x2000),
// such as Low (LW / S-1-16-4096) or Untrusted (UN / S-1-16-0).
func hasLowMandatoryLabel(sddl string) bool {
	sacl := extractSACLSection(sddl)
	if sacl == "" {
		return false
	}
	for i := 0; i < len(sacl); i++ {
		if sacl[i] != '(' {
			continue
		}
		end := strings.IndexByte(sacl[i+1:], ')')
		if end < 0 {
			break
		}
		ace := sacl[i+1 : i+1+end]
		i += end + 1

		fields := strings.Split(ace, ";")
		if len(fields) < 6 || !strings.EqualFold(strings.TrimSpace(fields[0]), "ML") {
			continue
		}
		if isLowMandatoryTrustee(fields[5]) {
			return true
		}
	}
	return false
}

func extractSACLSection(sddl string) string {
	start := -1
	depth := 0
	for i := 0; i < len(sddl); i++ {
		switch sddl[i] {
		case '(':
			depth++
			continue
		case ')':
			if depth > 0 {
				depth--
			}
			continue
		}
		if depth != 0 || i+1 >= len(sddl) || sddl[i+1] != ':' {
			continue
		}
		tag := sddl[i]
		if tag >= 'a' && tag <= 'z' {
			tag -= 'a' - 'A'
		}
		if start < 0 {
			if tag == 'S' {
				start = i + 2
				i++
			}
			continue
		}
		if tag == 'O' || tag == 'G' || tag == 'D' || tag == 'S' {
			return sddl[start:i]
		}
	}
	if start >= 0 {
		return sddl[start:]
	}
	return ""
}

func isLowMandatoryTrustee(raw string) bool {
	trustee := strings.ToUpper(strings.TrimSpace(raw))
	if trustee == "LW" || trustee == "UN" {
		return true
	}
	if strings.HasPrefix(trustee, "S-1-16-") {
		rid, err := strconv.ParseUint(strings.TrimPrefix(trustee, "S-1-16-"), 10, 32)
		return err == nil && rid < 0x2000
	}
	return false
}
