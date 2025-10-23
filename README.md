# Video Streaming Platform

A secure, scalable video streaming platform built with Go, deployed on AWS using infrastructure as code (Terraform) and automated CI/CD (CircleCI).

## Overview

This platform enables secure video streaming from AWS S3 without exposing storage URLs to end users. Videos are proxied through a backend API, providing complete control over access, authentication, and analytics.

## Key Features

- **Secure Streaming**: S3 URLs never exposed to clients
- **HTTP Range Support**: Enable video seeking and scrubbing
- **MediaConvert Integration**: Automatic video transcoding and optimization
- **Scalable Architecture**: Auto-scaling ECS Fargate containers
- **CI/CD Pipeline**: Automated testing, building, and deployment
- **Infrastructure as Code**: Reproducible infrastructure with Terraform