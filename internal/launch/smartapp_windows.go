package launch

import "golang.org/x/sys/windows/registry"

// smartAppControl tells whether Windows blocks the programs that it does not know.
func smartAppControl() bool {
	k, err := registry.OpenKey(registry.LOCAL_MACHINE, `SYSTEM\CurrentControlSet\Control\CI\Policy`, registry.QUERY_VALUE)
	if err != nil {
		return false
	}
	defer k.Close()
	state, _, err := k.GetIntegerValue("VerifiedAndReputablePolicyState")
	return err == nil && state == 1 // 0: off, 2: evaluation, which blocks nothing
}
