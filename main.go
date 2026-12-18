package main

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/signal"
	"strings"
	"time"

	"github.com/anthropics/anthropic-sdk-go"
	"github.com/invopop/jsonschema"
) /*
	"bufio"
	"context"
	"encoding/json"
	""
	""
	""
	"fmt"
	"os"
	"time"
	"os/signal"
	""
	""
	"strings"

	"github.com/anthropics/anthropic-sdk-go"
	"github.com/invopop/jsonschema"
)

/*
 * ARCHIVED: the read_file, list_files, edit_file and fetch_url tools were
 * moved into their own files. This old copy is kept commented out for
 * reference; the whole block is safe to delete.
var ReadFileDefinition = ToolDefinition{
	Name:        "read_file",
	Description: "Read the contents of a given relative file path. Use this when you want to see what's inside a file. Do not use this with directory names.",
	InputSchema: ReadFileInputSchema,
	Function:    ReadFile,
}

type ReadFileInput struct {
	Path string `json:"path" jsonschema_description:"The relative path of a file in the working directory."`
}

var ReadFileInputSchema = GenerateSchema[ReadFileInput]()

func ReadFile(input json.RawMessage) (string, error) {
	readFileInput := ReadFileInput{}
	err := json.Unmarshal(input, &readFileInput)
	if err != nil {
		return "", fmt.Errorf("invalid tool input: %w", err)
	}

	content, err := os.ReadFile(readFileInput.Path)
	if err != nil {
		return "man, wrong input", err
	}
	return string(content), nil
}

var ListFilesDefinition = ToolDefinition{
	Name:        "list_files",
	Description: "List files and directories at a given path. If no path is provided, lists files in the current directory.",
	InputSchema: ListFilesInputSchema,
	Function:    ListFiles,
}

type ListFilesInput struct {
	Path string `json:"path,omitempty" jsonschema_description:"Optional relative path to list files from. Defaults to current directory if not provided."`
}

var ListFilesInputSchema = GenerateSchema[ListFilesInput]()

func ListFiles(input json.RawMessage) (string, error) {
	listFilesInput := ListFilesInput{}
	err := json.Unmarshal(input, &listFilesInput)
	if err != nil {
		return "man, wrong input", err
	}

	dir := "."
	if listFilesInput.Path != "" {
		dir = listFilesInput.Path
	}

	var files []string
	err = filepath.Walk(dir, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}

		relPath, err := filepath.Rel(dir, path)
		if err != nil {
			return err
		}

		if relPath != "." {
			if info.IsDir() {
				files = append(files, relPath+"/")
			} else {
				files = append(files, relPath)
			}
		}
		return nil
	})

	if err != nil {
		return "", err
	}

	result, err := json.Marshal(files)
	if err != nil {
		return "", err
	}

	return string(result), nil
}

var EditFileDefinition = ToolDefinition{
	Name: "edit_file",
	Description: `Make edits to a text file.

Replaces 'old_str' with 'new_str' in the given file. 'old_str' and 'new_str' MUST be different from each other.

If the file specified with path doesn't exist, it will be created.
`,
	InputSchema: EditFileInputSchema,
	Function:    EditFile,
}

type EditFileInput struct {
	Path   string `json:"path" jsonschema_description:"The path to the file"`
	OldStr string `json:"old_str" jsonschema_description:"Text to search for - must match exactly and must only have one match exactly"`
	NewStr string `json:"new_str" jsonschema_description:"Text to replace old_str with"`
}

func createNewFile(filePath, content string) (string, error) {
	dir := path.Dir(filePath)
	if dir != "." {
		err := os.MkdirAll(dir, 0755)
		if err != nil {
			return "", fmt.Errorf("failed to create directory: %w", err)
		}
	}

	err := os.WriteFile(filePath, []byte(content), 0644)
	if err != nil {
		return "", fmt.Errorf("failed to create file: %w", err)
	}

	return fmt.Sprintf("Successfully created file %s", filePath), nil
}

func EditFile(input json.RawMessage) (string, error) {
	editFileInput := EditFileInput{}
	err := json.Unmarshal(input, &editFileInput)
	if err != nil {
		return "", err
	}

	if editFileInput.Path == "" || editFileInput.OldStr == editFileInput.NewStr {
		return "", fmt.Errorf("invalid input parameters")
	}

	content, err := os.ReadFile(editFileInput.Path)
	if err != nil {
		if os.IsNotExist(err) && editFileInput.OldStr == "" {
			return createNewFile(editFileInput.Path, editFileInput.NewStr)
		}
		return "", err
	}

	oldContent := string(content)
	newContent := strings.Replace(oldContent, editFileInput.OldStr, editFileInput.NewStr, -1)

	if oldContent == newContent && editFileInput.OldStr != "" {
		return "", fmt.Errorf("old_str not found in file")
	}

	err = os.WriteFile(editFileInput.Path, []byte(newContent), 0644)
	if err != nil {
		return "", err
	}

	return "OK", nil
}

var _ = 0 // EditFileInputSchema moved to edit_file.go

var FetchURLDefinition = ToolDefinition{
	Name:        "fetch_url",
	Description: "Fetch a web page by URL over http or https and return its contents (HTML or text). The response is limited to 100000 bytes by default. Use this to read websites on the internet.",
	InputSchema: FetchURLInputSchema,
	Function:    FetchURL,
}

type FetchURLInput struct {
	URL      string `json:"url" jsonschema_description:"The full URL to fetch, including scheme (http:// or https://)"`
	MaxBytes int    `json:"max_bytes,omitempty" jsonschema_description:"Optional limit on the number of bytes returned. Defaults to 100000."`
}

var FetchURLInputSchema = GenerateSchema[FetchURLInput]()

const (
	fetchURLDefaultLimit = 100000
	fetchURLTimeout      = 20 * time.Second
)

func FetchURL(input json.RawMessage) (string, error) {
	fetchInput := FetchURLInput{}
	err := json.Unmarshal(input, &fetchInput)
	if err != nil {
		return "", fmt.Errorf("invalid tool input: %w", err)
	}

	if fetchInput.URL == "" {
		return "", fmt.Errorf("url is required")
	}

	parsedURL, err := url.Parse(fetchInput.URL)
	if err != nil {
		return "", fmt.Errorf("invalid url: %w", err)
	}
	if parsedURL.Scheme != "http" && parsedURL.Scheme != "https" {
		return "", fmt.Errorf("only http and https schemes are supported")
	}

	limit := fetchInput.MaxBytes
	if limit <= 0 {
		limit = fetchURLDefaultLimit
	}

	ctx, cancel := context.WithTimeout(context.Background(), fetchURLTimeout)
	defer cancel()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, fetchInput.URL, nil)
	if err != nil {
		return "", fmt.Errorf("failed to create request: %w", err)
	}
	req.Header.Set("User-Agent", "Mozilla/5.0 (compatible; ShuburshunchicAgent/1.0)")

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return "", fmt.Errorf("failed to fetch url: %w", err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, int64(limit)+1))
	if err != nil {
		return "", fmt.Errorf("failed to read response body: %w", err)
	}

	truncated := false
	if len(body) > limit {
		body = body[:limit]
		truncated = true
	}

	header := fmt.Sprintf("status: %s\ncontent-type: %s\n", resp.Status, resp.Header.Get("Content-Type"))
	if truncated {
		header += fmt.Sprintf("note: content truncated to %d bytes\n", limit)
	}

	return header + "\n" + string(body), nil
}

*/

func GenerateSchema[T any]() anthropic.ToolInputSchemaParam {
	reflector := jsonschema.Reflector{
		AllowAdditionalProperties: false,
		DoNotReference:            true,
	}
	var v T

	schema := reflector.Reflect(v)

	return anthropic.ToolInputSchemaParam{
		Properties: schema.Properties,
	}
}

// agentModel is the model used by the main agent and by the context
// compression sub-agent (see context.go).
const agentModel = anthropic.Model("glm-5.3")

func main() {
	loadEnv(".env")
	client := anthropic.NewClient()

	lines := make(chan string)
	go func() {
		scanner := bufio.NewScanner(os.Stdin)
		for scanner.Scan() {
			lines <- scanner.Text()
		}
		close(lines)
	}()
	getUserMessage := func() (string, bool) {
		const pasteWindow = 100 * time.Millisecond
		first, ok := <-lines
		if !ok {
			return "", false
		}
		// lines arriving within pasteWindow (a multi-line paste from the
		// clipboard) are merged into a single user message
		message := first
		for {
			select {
			case next, ok := <-lines:
				if !ok {
					return message, true // stdin closed, deliver the rest
				}
				message += "\n" + next
			case <-time.After(pasteWindow):
				return message, true
			}
		}
	}
	tools := []ToolDefinition{
		ReadFileDefinition,
		ListFilesDefinition,
		EditFileDefinition,
		FetchURLDefinition,
		GoogleSearchDefinition,
		PlaySoundDefinition,
		RunCommandDefinition}
	systemPrompt, err := loadSystemPrompt(systemPromptFile)
	if err != nil {
		fmt.Printf("Error: %s\n", err.Error())
		return
	}

	agent := NewAgent(&client, getUserMessage, tools, systemPrompt)
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	err = agent.Run(ctx)
	if err != nil {
		fmt.Printf("Error: %s\n", err.Error())
	}
}

const systemPromptFile = "system_prompt.txt"

// loadEnv reads simple KEY=VALUE pairs from a .env file and exports the ones
// that are not already set in the environment.
func loadEnv(path string) {
	content, err := os.ReadFile(path)
	if err != nil {
		return
	}
	for _, line := range strings.Split(string(content), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		key, value, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		key = strings.TrimSpace(key)
		value = strings.Trim(strings.TrimSpace(value), `"'`)
		if key != "" && os.Getenv(key) == "" {
			os.Setenv(key, value)
		}
	}
}

func loadSystemPrompt(path string) (string, error) {
	content, err := os.ReadFile(path)
	if err != nil {
		return "", fmt.Errorf("failed to load system prompt from %s: %w", path, err)
	}
	return strings.TrimSpace(string(content)), nil
}

func NewAgent(
	client *anthropic.Client,
	getUserMessage func() (string, bool),
	tools []ToolDefinition,
	systemPrompt string,
) *Agent {
	contextTokenLimit := envInt("CONTEXT_TOKEN_LIMIT", defaultContextTokenLimit)
	contextKeepTokens := envInt("CONTEXT_KEEP_TOKENS", defaultContextKeepTokens)
	if contextKeepTokens >= contextTokenLimit {
		contextKeepTokens = contextTokenLimit / 2
	}
	// context compression settings (see context.go): the dropped history is
	// summarized by a sub-agent unless CONTEXT_SUMMARY=off
	contextSummary := envBool("CONTEXT_SUMMARY", true)
	contextSummaryTokens := envInt("CONTEXT_SUMMARY_TOKENS", defaultContextSummaryTokens)
	if contextSummaryTokens <= 0 {
		contextSummaryTokens = defaultContextSummaryTokens
	}
	return &Agent{
		client:         client,
		getUserMessage: getUserMessage,
		tools:          tools,
		systemPrompt:   systemPrompt,
		contextTokenLimit:    contextTokenLimit,
		contextKeepTokens:    contextKeepTokens,
		contextSummary:       contextSummary,
		contextSummaryTokens: contextSummaryTokens,
	}
}

type Agent struct {
	client         *anthropic.Client
	getUserMessage func() (string, bool)
	tools          []ToolDefinition
	systemPrompt   string

	// context compression settings (see context.go), in estimated tokens:
	// old messages are dropped above the limit; the kept tail targets keep;
	// the dropped part is summarized by a sub-agent (see context.go)
	contextTokenLimit    int
	contextKeepTokens    int
	contextSummary       bool
	contextSummaryTokens int
}

func (a *Agent) Run(ctx context.Context) error {
	conversation := []anthropic.MessageParam{}

	fmt.Println("Chat with Shuburshunchic (use 'ctrl-c' to quit)")

	readUserInput := true
	for {
		if readUserInput {
			fmt.Print("You: ")
			userInput, ok := a.getUserMessage()
			if !ok {
				break
			}
			runAt := time.Now().Format("2006-01-02 15:04:05")
			userMessage := anthropic.NewUserMessage(anthropic.NewTextBlock("time now: " + runAt + " message: " + userInput))
			conversation = append(conversation, userMessage)
		}

		// compress the context when it grows too large (see context.go):
		// a sub-agent summarizes the dropped history
		conversation = a.compressContext(ctx, conversation)

		message, err := a.runInference(ctx, conversation)
		if err != nil {
			return err
		}
		conversation = append(conversation, message.ToParam())

		toolResults := []anthropic.ContentBlockParamUnion{}
		for _, content := range message.Content {
			switch content.Type {
			case "text":
				fmt.Printf("agent: %s\n", content.Text)
			case "tool_use":
				result := a.executeTool(content.ID, content.Name, content.Input)
				toolResults = append(toolResults, result)
			}
		}
		if len(toolResults) == 0 {
			readUserInput = true
			continue
		}
		readUserInput = false
		conversation = append(conversation, anthropic.NewUserMessage(toolResults...))
	}

	return nil
}

func (a *Agent) executeTool(id, name string, input json.RawMessage) anthropic.ContentBlockParamUnion {
	var toolDef ToolDefinition
	var found bool
	for _, tool := range a.tools {
		if tool.Name == name {
			toolDef = tool
			found = true
			break
		}
	}
	if !found {
		return anthropic.NewToolResultBlock(id, "tool not found", true)
	}

	fmt.Printf("tool: %s(%s)\n", name, input)
	response, err := toolDef.Function(input)
	if err != nil {
		return anthropic.NewToolResultBlock(id, err.Error(), true)
	}
	return anthropic.NewToolResultBlock(id, response, false)
}

func (a *Agent) runInference(ctx context.Context, conversation []anthropic.MessageParam) (*anthropic.Message, error) {
	anthropicTools := []anthropic.ToolUnionParam{}
	for _, tool := range a.tools {
		anthropicTools = append(anthropicTools, anthropic.ToolUnionParam{
			OfTool: &anthropic.ToolParam{
				Name:        tool.Name,
				Description: anthropic.String(tool.Description),
				InputSchema: tool.InputSchema,
			},
		})
	}

	message, err := a.client.Messages.New(ctx, anthropic.MessageNewParams{
		Model:     agentModel,
		MaxTokens: int64(7000),
		Messages:  conversation,
		System:    []anthropic.TextBlockParam{{Text: a.systemPrompt}},
		Tools:     anthropicTools,
	})
	return message, err
}

type ToolDefinition struct {
	Name        string                         `json:"name"`
	Description string                         `json:"description"`
	InputSchema anthropic.ToolInputSchemaParam `json:"input_schema"`
	Function    func(input json.RawMessage) (string, error)
}