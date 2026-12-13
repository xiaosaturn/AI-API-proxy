const configuredAPIBaseURL = document.documentElement.dataset.publicApiBaseUrl?.trim()

export const publicAPIBaseURL = configuredAPIBaseURL || 'https://api.xiaosaturn.com/v1'
