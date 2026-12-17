package sdk

// Storage keeps a project's outputs somewhere other than the machine that
// builds them, so everyone building against it shares them. Outputs are
// content-addressed: a reference is sha256:<hex> of the bytes.
//
// Bytes never pass through the plugin. Has says what the storage holds;
// PutURL and GetURL say where orc sends and fetches a file, and orc moves the
// bytes itself, within the plugin's approved hosts. Each call runs in a fresh
// plugin instance, so a storage plugin keeps nothing between calls.
//
// Return your storage's ID for an upload in Transfer.ID. orc keeps it in the
// project's state and passes it back as File.ID, so a storage plugin never has to
// find a file by its hash on its storage.
type Storage interface {
	// Has describes the files the storage holds, leaving out the rest. Each
	// carries the ID orc recorded for it, if any; one whose ID the storage no
	// longer knows is not held. Return a file's ID when it differs.
	Has(files []File) ([]File, error)

	// PutURL says how to upload a file the storage does not hold yet, and
	// the ID the file will have.
	PutURL(f File) (*Transfer, error)

	// GetURL says how to download a file the storage holds, given its ref
	// and the ID orc recorded. Return a CodeNotFound error for one it does
	// not hold.
	GetURL(f File) (*Transfer, error)
}

// Transfer is a request orc makes for a storage plugin: the upload of a file as the
// body, or the download of one. The host must be among the plugin's approved
// hosts, and Credential, when set, names an approved credential orc adds.
type Transfer struct {
	URL        string            `json:"url"`
	Method     string            `json:"method,omitempty"`
	Headers    map[string]string `json:"headers,omitempty"`
	Credential string            `json:"credential,omitempty"`

	// ID is the storage's ID for an uploaded file, which orc records once
	// the upload succeeds. Only PutURL sets it.
	ID string `json:"id,omitempty"`
}

type storageHasRequest struct {
	Files []File `json:"files"`
}

type storageHasResponse struct {
	Files []File `json:"files"`
}

// ---- Exports ----

func registeredStorage() (Storage, error) {
	if registered == nil || registered.Storage == nil {
		return nil, Errorf(CodeNotFound, "the plugin registered no storage")
	}

	return registered.Storage, nil
}

//go:wasmexport storage_has
func storageHas() int32 {
	return handle(func(req storageHasRequest) (storageHasResponse, error) {
		b, err := registeredStorage()
		if err != nil {
			return storageHasResponse{}, err
		}

		files, err := b.Has(req.Files)
		if files == nil {
			files = []File{}
		}

		return storageHasResponse{Files: files}, err
	})
}

//go:wasmexport storage_put_url
func storagePutURL() int32 {
	return handle(func(req File) (*Transfer, error) {
		b, err := registeredStorage()
		if err != nil {
			return nil, err
		}

		return b.PutURL(req)
	})
}

//go:wasmexport storage_get_url
func storageGetURL() int32 {
	return handle(func(req File) (*Transfer, error) {
		b, err := registeredStorage()
		if err != nil {
			return nil, err
		}

		return b.GetURL(req)
	})
}
