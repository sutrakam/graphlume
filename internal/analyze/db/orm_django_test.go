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

// A model is queried in views.py and serializers.py, not in models.py. The
// use is staged as a reference to the imported class, for the whole-run
// pass to bind to the table models.py declares. A name imported from a
// module that is not a models module (a renderer) and a lower-case receiver
// (boto3's s3.objects) are not models.
func TestORMDjangoUsesInAnotherFileAreStaged(t *testing.T) {
	src := `from rest_framework import generics
from .models import Article, Comment as C
from conduit.apps.profiles.models import Profile
from .renderers import ArticleJSONRenderer


class ArticleViewSet(generics.ListAPIView):
    queryset = Article.objects.select_related('author', 'author__user')

    def create(self, request):
        profile = Profile.objects.get(user=request.user)
        C.objects.create(author=profile)
        ArticleJSONRenderer.objects.filter(x=1)
        s3.objects.filter(Prefix="a")
`
	checkSummary(t, "conduit/apps/articles/views.py", src, []string{
		"8 django.select_related READ @entity:.models:article certain",
		"11 django.get READ @entity:conduit.apps.profiles.models:profile certain",
		"12 django.create WRITE @entity:.models:comment certain",
	})
}
