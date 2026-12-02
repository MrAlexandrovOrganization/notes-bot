package noteedit

// MaxContentBytes keeps Markdown and its editor metadata below the gRPC message limit.
const MaxContentBytes = 3 << 20
