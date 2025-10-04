package handler

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path/filepath"

	"github.com/gin-gonic/gin"
	qdrantgo "github.com/qdrant/go-client/qdrant"
	"github.com/tmc/langchaingo/documentloaders"
	"github.com/tmc/langchaingo/embeddings"
	"github.com/tmc/langchaingo/llms"
	"github.com/tmc/langchaingo/llms/openai"
	"github.com/tmc/langchaingo/schema"
	"github.com/tmc/langchaingo/textsplitter"
	"github.com/tmc/langchaingo/vectorstores"
	"github.com/tmc/langchaingo/vectorstores/qdrant"
)

const (
	vectorDimensions = 1536
	similarDocsCount = 3
	similarityThreshold = 0.7
	chunkSize = 1000
	chunkOverlap = 200
)

type PDFHandler struct {
	llm      *openai.LLM
	embedder embeddings.Embedder
	qdrantClient *qdrantgo.Client
	qdrantUrl *url.URL
	qdrantApiKey string
}

func NewPDFHandler(qdrantURL, apiKey string, portQdrant int, useTLS bool) (*PDFHandler, error) {
	llm, err := openai.New()
	if err != nil {
		return nil, fmt.Errorf("failed to create OpenAI client: %w", err)
	}

	embedder, err := embeddings.NewEmbedder(llm)
	if err != nil {
		return nil, fmt.Errorf("failed to create embedder: %w", err)
	}

	parsedURL, err := url.Parse(qdrantURL)
	if err != nil {
		return nil, fmt.Errorf("failed to parse Qdrant URL: %w", err)
	}

	qdrantClient, err := qdrantgo.NewClient(&qdrantgo.Config{
		Host: parsedURL.Host,
		APIKey: apiKey,
		Port: portQdrant,
		UseTLS: useTLS,
	})

	if err != nil {
		return nil, fmt.Errorf("failed to create Qdrant client: %w", err)
	}

	return &PDFHandler{
		llm:      llm,
		embedder: embedder,
		qdrantClient: qdrantClient,
		qdrantUrl: parsedURL,
		qdrantApiKey: apiKey,
	}, nil
}


func (h *PDFHandler) GetOrCreateCollection(collectionName string, checkExisting bool) (*qdrant.Store, error) {
	colExists, err := h.qdrantClient.CollectionExists(context.Background(), collectionName)

	if err != nil {
		return nil, fmt.Errorf("failed to check if collection exists: %w", err)
	}

	if colExists && checkExisting {
		return nil, fmt.Errorf("collection already exists")
	}

	if !colExists {
		h.qdrantClient.CreateCollection(context.Background(), &qdrantgo.CreateCollection{	
			CollectionName: collectionName,
			VectorsConfig: qdrantgo.NewVectorsConfig(
				&qdrantgo.VectorParams{
					Size: vectorDimensions,
					Distance: qdrantgo.Distance_Cosine,
				},	
			),
		})
	}
	
	langchainStore, err := qdrant.New(
		qdrant.WithURL(*h.qdrantUrl),
		qdrant.WithCollectionName(collectionName),
		qdrant.WithEmbedder(h.embedder),
		qdrant.WithAPIKey(h.qdrantApiKey),
	)

	if err != nil {
		return nil, fmt.Errorf("failed to create Qdrant store: %w", err)
	}

	return &langchainStore, nil
}

func (h *PDFHandler) HandlePDFUpload(c *gin.Context) {
	file, err := c.FormFile("file")
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "No file uploaded"})
		return
	}

	if filepath.Ext(file.Filename) != ".pdf" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "File must be a PDF"})
		return
	}

	src, err := file.Open()
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to open file"})
		return
	}
	defer src.Close()

	buf := make([]byte, file.Size)
	_, err = io.ReadFull(src, buf)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to read file"})
		return
	}

	loader := documentloaders.NewPDF(bytes.NewReader(buf), file.Size)
	docs, err := loader.Load(context.Background())
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to load PDF"})
		return
	}

	split := textsplitter.NewRecursiveCharacter(
		textsplitter.WithChunkSize(chunkSize),
		textsplitter.WithChunkOverlap(chunkOverlap),
	)
	splitDocs, err := split.SplitText(docs[0].PageContent)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to split documents"})
		return
	}

	var documents []schema.Document
	for _, text := range splitDocs {
		documents = append(documents, schema.Document{
			PageContent: text,
			Metadata:    docs[0].Metadata,
		})
	}

	collectionStore, err := h.GetOrCreateCollection(file.Filename, true)

	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to create collection"})
		return
	}

	_, err = collectionStore.AddDocuments(context.Background(), documents)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to store embeddings"})
		fmt.Println(err)
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"message": "PDF processed successfully",
		"chunks":  len(documents),
	})
}

func (h *PDFHandler) ChatWithPDFs(c *gin.Context) {
	var request struct {
		Query string `json:"query" binding:"required"`
		CollectionName string `json:"collection_name" binding:"required"`
	}
	if err := c.ShouldBindJSON(&request); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Query is required"})
		return
	}

	collectionStore, err := h.GetOrCreateCollection(request.CollectionName, false)

	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to get collection"})
		return
	}

	docs, err := collectionStore.SimilaritySearch(
		context.Background(),
		request.Query,
		similarDocsCount,
		vectorstores.WithScoreThreshold(similarityThreshold),
	)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to search documents"})
		return
	}

	var contextText string
	for i, doc := range docs {
		contextText += fmt.Sprintf("Document %d: %s\n\n", i+1, doc.PageContent)
	}

	prompt := fmt.Sprintf(`
	You are a helpful assistant that answers questions based on the provided context.
	
	Context:
	%s

	User question: %s

	Please answer the question based only on the information provided in the context above.
	If the context doesn't contain enough information to answer the question, please say so.`,
	contextText, request.Query)

	ctx := context.Background()
	completion, err := h.llm.GenerateContent(ctx, []llms.MessageContent{
		llms.TextParts(llms.ChatMessageTypeSystem, "You are a helpful assistant that answers questions based on the provided context."),
		llms.TextParts(llms.ChatMessageTypeHuman, prompt),
	})
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to generate response"})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"response": completion.Choices[0].Content,
		"sources":  docs,
	})
}

func (h *PDFHandler) ListCollections(c *gin.Context) {
	collections, err := h.qdrantClient.ListCollections(context.Background())
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to get collections"})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"collections": collections,
	})
}