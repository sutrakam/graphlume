package db

import (
	"strings"
	"testing"
)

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
		// Its base is another file's to call a model: the class's own table
		// is staged with it.
		"8 django.model DDL @entity:~<own/articles_article/conduit.apps.core.models|timestampedmodel:article",
		"12 django.model DDL articles_tag",
		// rest_framework.serializers is no module that keeps models: the
		// binding pass gives this one no table.
		"16 django.model DDL @entity:~<own/articles_articleserializer/rest_framework.serializers|modelserializer:articleserializer",
	})
}

// Within one file: an abstract model has no table however far down it says
// so, one on it does, a proxy has its base's, and the app is the directory
// above a models package.
func TestORMDjangoInheritanceInOneFile(t *testing.T) {
	long := strings.Repeat("    f = models.IntegerField()\n", 80)
	src := "from django.db import models\nfrom pydantic import BaseModel\n" +
		"class AuditModel(models.Model):\n" + long + "    class Meta:\n        abstract = True\n" +
		`class Order(AuditModel):
    pass
class PaidOrder(Order):
    class Meta:
        proxy = True
class Gift(Order):
    class Meta:
        app_label = "gifts"
class Error(Exception):
    pass
def f():
    PaidOrder.objects.all()
`
	checkSummary(t, "shop/models/order.py", src, []string{
		"86 django.model DDL shop_order",
		"88 django.model DDL shop_order",
		"91 django.model DDL gifts_gift",
		"97 django.all READ shop_order",
	})
}

// Within one file: ApplicationRecord and another abstract class have no
// table, and a model on a concrete model shares its table.
func TestORMActiveRecordInheritance(t *testing.T) {
	checkSummary(t, "app/models/all.rb", `class ApplicationRecord < ActiveRecord::Base
  self.abstract_class = true
end
class Tenant < ApplicationRecord
  self.abstract_class = true
end
class User < Tenant
end
class Admin < User
end
class Order < Remote
end
class Failure < StandardError
end
`, []string{
		"7 activerecord.model DDL users",
		"9 activerecord.model DDL users",
		"11 activerecord.model DDL @entity:~<shared/orders/|remote:order",
		"13 activerecord.model DDL @entity:~<shared/failures/|standarderror:failure",
	})
	// Outside app/models an unknown base says nothing.
	checkSummary(t, "app/services/pay.rb", "class Pay < BaseService\nend\n", nil)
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
