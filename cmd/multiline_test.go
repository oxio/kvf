package cmd

import (
	"bytes"
	"io"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestGetMultiLineValue_DoubleQuote(t *testing.T) {
	content := `KEY1="line1
line2
line3"
KEY2=simple
`
	tmpFile, err := createRandomTestFileWithContent(content)
	if err != nil {
		t.Fatalf("Error setting up test file: %v", err)
	}
	defer removeTestFile(tmpFile.Name())

	cmd := newGetCmd()
	outBuff := bytes.NewBufferString("")
	cmd.SetOut(outBuff)
	cmd.SetArgs([]string{tmpFile.Name(), "KEY1"})

	err = cmd.Execute()
	assert.NoError(t, err)

	outContent, err := io.ReadAll(outBuff)
	assert.NoError(t, err)
	assert.Equal(t, "line1\nline2\nline3", string(outContent))
}

func TestGetMultiLineValue_SingleQuote(t *testing.T) {
	content := `KEY1='line1
line2
line3'
KEY2=simple
`
	tmpFile, err := createRandomTestFileWithContent(content)
	if err != nil {
		t.Fatalf("Error setting up test file: %v", err)
	}
	defer removeTestFile(tmpFile.Name())

	cmd := newGetCmd()
	outBuff := bytes.NewBufferString("")
	cmd.SetOut(outBuff)
	cmd.SetArgs([]string{tmpFile.Name(), "KEY1"})

	err = cmd.Execute()
	assert.NoError(t, err)

	outContent, err := io.ReadAll(outBuff)
	assert.NoError(t, err)
	assert.Equal(t, "line1\nline2\nline3", string(outContent))
}

func TestGetMultiLineValue_WithEmptyLine(t *testing.T) {
	content := `KEY1="line1

line3"
`
	tmpFile, err := createRandomTestFileWithContent(content)
	if err != nil {
		t.Fatalf("Error setting up test file: %v", err)
	}
	defer removeTestFile(tmpFile.Name())

	cmd := newGetCmd()
	outBuff := bytes.NewBufferString("")
	cmd.SetOut(outBuff)
	cmd.SetArgs([]string{tmpFile.Name(), "KEY1"})

	err = cmd.Execute()
	assert.NoError(t, err)

	outContent, err := io.ReadAll(outBuff)
	assert.NoError(t, err)
	assert.Equal(t, "line1\n\nline3", string(outContent))
}

func TestSetMultiLineValue(t *testing.T) {
	filePath := getRandomTestFilePath()
	defer removeTestFile(filePath)

	cmd := newSetCmd()
	cmd.SetArgs([]string{filePath, "KEY", "line1\nline2\nline3"})

	err := cmd.Execute()
	assert.NoError(t, err)

	// Verify file content
	assertFileContentEquals(t, filePath, "KEY=\"line1\nline2\nline3\"\n")

	// Now get the value back
	getCmd := newGetCmd()
	outBuff := bytes.NewBufferString("")
	getCmd.SetOut(outBuff)
	getCmd.SetArgs([]string{filePath, "KEY"})

	err = getCmd.Execute()
	assert.NoError(t, err)

	outContent, err := io.ReadAll(outBuff)
	assert.NoError(t, err)
	assert.Equal(t, "line1\nline2\nline3", string(outContent))
}

func TestMultiLineRoundTrip(t *testing.T) {
	filePath := getRandomTestFilePath()
	defer removeTestFile(filePath)

	multiLineValue := "First line\nSecond line\nThird line"

	// Set the multi-line value
	setCmd := newSetCmd()
	setCmd.SetArgs([]string{filePath, "MULTI_KEY", multiLineValue})
	err := setCmd.Execute()
	assert.NoError(t, err)

	// Get the value back
	getCmd := newGetCmd()
	outBuff := bytes.NewBufferString("")
	getCmd.SetOut(outBuff)
	getCmd.SetArgs([]string{filePath, "MULTI_KEY"})
	err = getCmd.Execute()
	assert.NoError(t, err)

	outContent, err := io.ReadAll(outBuff)
	assert.NoError(t, err)
	assert.Equal(t, multiLineValue, string(outContent))
}

func TestMultiLineWithOtherItems(t *testing.T) {
	content := `KEY1=simple
KEY2="multi
line"
KEY3=another
`
	tmpFile, err := createRandomTestFileWithContent(content)
	if err != nil {
		t.Fatalf("Error setting up test file: %v", err)
	}
	defer removeTestFile(tmpFile.Name())

	// Get KEY1
	cmd1 := newGetCmd()
	outBuff1 := bytes.NewBufferString("")
	cmd1.SetOut(outBuff1)
	cmd1.SetArgs([]string{tmpFile.Name(), "KEY1"})
	err = cmd1.Execute()
	assert.NoError(t, err)
	out1, _ := io.ReadAll(outBuff1)
	assert.Equal(t, "simple", string(out1))

	// Get KEY2
	cmd2 := newGetCmd()
	outBuff2 := bytes.NewBufferString("")
	cmd2.SetOut(outBuff2)
	cmd2.SetArgs([]string{tmpFile.Name(), "KEY2"})
	err = cmd2.Execute()
	assert.NoError(t, err)
	out2, _ := io.ReadAll(outBuff2)
	assert.Equal(t, "multi\nline", string(out2))

	// Get KEY3
	cmd3 := newGetCmd()
	outBuff3 := bytes.NewBufferString("")
	cmd3.SetOut(outBuff3)
	cmd3.SetArgs([]string{tmpFile.Name(), "KEY3"})
	err = cmd3.Execute()
	assert.NoError(t, err)
	out3, _ := io.ReadAll(outBuff3)
	assert.Equal(t, "another", string(out3))
}

func TestMultiLineWithEscapedQuote(t *testing.T) {
	content := `KEY="line with \"quote
continues"
`
	tmpFile, err := createRandomTestFileWithContent(content)
	if err != nil {
		t.Fatalf("Error setting up test file: %v", err)
	}
	defer removeTestFile(tmpFile.Name())

	cmd := newGetCmd()
	outBuff := bytes.NewBufferString("")
	cmd.SetOut(outBuff)
	cmd.SetArgs([]string{tmpFile.Name(), "KEY"})

	err = cmd.Execute()
	assert.NoError(t, err)

	outContent, err := io.ReadAll(outBuff)
	assert.NoError(t, err)
	assert.Equal(t, "line with \"quote\ncontinues", string(outContent))
}

func TestQuoteRoundTrip_Issue22(t *testing.T) {
	roundTrip := func(t *testing.T, key, val string) {
		t.Helper()
		filePath := getRandomTestFilePath()
		defer removeTestFile(filePath)

		setCmd := newSetCmd()
		setCmd.SetArgs([]string{filePath, key, val})
		assert.NoError(t, setCmd.Execute())

		// Setting another key rewrites the file; verify the first key survives intact.
		setOtherCmd := newSetCmd()
		setOtherCmd.SetArgs([]string{filePath, "OTHER", "ok"})
		assert.NoError(t, setOtherCmd.Execute())

		getCmd := newGetCmd()
		outBuff := bytes.NewBufferString("")
		getCmd.SetOut(outBuff)
		getCmd.SetArgs([]string{filePath, key})
		assert.NoError(t, getCmd.Execute())
		got, err := io.ReadAll(outBuff)
		assert.NoError(t, err)
		assert.Equal(t, val, string(got))

		getOtherCmd := newGetCmd()
		otherBuff := bytes.NewBufferString("")
		getOtherCmd.SetOut(otherBuff)
		getOtherCmd.SetArgs([]string{filePath, "OTHER"})
		assert.NoError(t, getOtherCmd.Execute())
		gotOther, err := io.ReadAll(otherBuff)
		assert.NoError(t, err)
		assert.Equal(t, "ok", string(gotOther))
	}

	cases := []struct {
		name string
		val  string
	}{
		{"wrapped in double quotes", `"x"`},
		{"wrapped in single quotes", `'x'`},
		{"unbalanced double quote", `"unbalanced`},
		{"unbalanced single quote", `'unbalanced`},
		{"single double quote", `"`},
		{"single single quote", `'`},
		{"escaped quotes literal", `\"x\"`},
		{"multiline with quotes", "multi\n\"line\""},
		{"multiline with trailing backslash", "multi\\\n\"line\"\\"},
		{"leading and trailing newlines", "\nhello\n"},
		{"leading space and quote", ` "quoted" `},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			roundTrip(t, "K", tc.val)
		})
	}
}

func TestUpdateSingleQuotedKeyWithSingleQuote(t *testing.T) {
	tmpFile, err := createRandomTestFileWithContent("K='initial'\n")
	assert.NoError(t, err)
	defer removeTestFile(tmpFile.Name())

	setCmd := newSetCmd()
	setCmd.SetArgs([]string{tmpFile.Name(), "K", `it's a \ test`})
	assert.NoError(t, setCmd.Execute())

	getCmd := newGetCmd()
	outBuff := bytes.NewBufferString("")
	getCmd.SetOut(outBuff)
	getCmd.SetArgs([]string{tmpFile.Name(), "K"})
	assert.NoError(t, getCmd.Execute())

	got, err := io.ReadAll(outBuff)
	assert.NoError(t, err)
	assert.Equal(t, `it's a \ test`, string(got))
}

func TestSetRejectsUnclosedMultiLineFile(t *testing.T) {
	original := "C=\"unbalanced\n"
	tmpFile, err := createRandomTestFileWithContent(original)
	assert.NoError(t, err)
	defer removeTestFile(tmpFile.Name())

	setCmd, _, _ := setUpTestSetCmd()
	setCmd.SetArgs([]string{tmpFile.Name(), "NEXT", "ok"})
	err = setCmd.Execute()
	assert.Error(t, err)
	assert.Contains(t, err.Error(), "unclosed multi-line value")

	// File must not be corrupted or truncated
	assertFileContentEquals(t, tmpFile.Name(), original)
}
