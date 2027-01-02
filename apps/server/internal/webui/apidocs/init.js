window.ui = SwaggerUIBundle({
  url: '/openapi.json',
  dom_id: '#swagger-ui',
  deepLinking: true,
  docExpansion: 'full',
  displayRequestDuration: true,
  // The default badge would send the document's address to validator.swagger.io.
  validatorUrl: null,
});
