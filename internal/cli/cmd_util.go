package cli

func errOrOK(err error) string {
	if err != nil {
		return err.Error()
	}
	return "ok"
}
