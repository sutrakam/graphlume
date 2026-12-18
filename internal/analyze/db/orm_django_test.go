package db

import "testing"

// A DRF serializer, a form and an admin class are not models: their base's
// text holds "Model" (`serializers.ModelSerializer`) and each was listed as
// a table named `<app>_<class>`. A model on an abstract base from another
// app (`TimestampedModel`) still is one.
func TestORMDjangoOnlyModelsDeclareTables(t *testing.T) {
	src := `from django import forms
from django.contrib import admin
from django.db import models
from rest_framework import serializers
from conduit.apps.core.models import TimestampedModel


class Article(TimestampedModel):
    title = models.CharField(max_length=255)


class Tag(models.Model):
    tag = models.CharField(max_length=255)


class ArticleSerializer(serializers.ModelSerializer):
    class Meta:
        model = Article


class TagForm(forms.ModelForm):
    pass


class TagAdmin(admin.ModelAdmin):
    pass


class TagViewSet(ModelViewSet):
    pass
`
	checkSummary(t, "articles/models.py", src, []string{
		"8 django.model DDL articles_article",
		"12 django.model DDL articles_tag",
	})
}
