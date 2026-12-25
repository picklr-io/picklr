package ir

// TestFile is a `picklr test` file (Test.pkl).
type TestFile struct {
	// Configuration is the configuration under test, relative to the file.
	Configuration string     `pkl:"configuration"`
	Runs          []*TestRun `pkl:"runs"`
}

// TestRun is one run of a test file.
type TestRun struct {
	Name        string            `pkl:"name"`
	Command     string            `pkl:"command"`
	Props       map[string]string `pkl:"props"`
	Expect      *TestExpect       `pkl:"expect"`
	ExpectError *string           `pkl:"expectError"`
}

// TestExpect is what a run must find; nil maps aren't checked.
type TestExpect struct {
	Actions map[string]string `pkl:"actions"`
	Outputs map[string]any    `pkl:"outputs"`
	Checks  map[string]string `pkl:"checks"`
	// Attributes are resources' attributes after an apply run, by address.
	Attributes map[string]map[string]any `pkl:"attributes"`
}
