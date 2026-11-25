package pipeline

import (
	"strings"
	"testing"
)

func TestTransformIpynbToPython(t *testing.T) {
	sampleNotebook := `{
 "cells": [
  {
   "cell_type": "markdown",
   "metadata": {},
   "source": [
    "# Data Analysis\n",
    "Here is an overview."
   ]
  },
  {
   "cell_type": "code",
   "execution_count": 1,
   "metadata": {},
   "outputs": [],
   "source": [
    "import math\n",
    "%matplotlib inline\n",
    "def calculate(x):\n",
    "    return math.sqrt(x)\n"
   ]
  }
 ],
 "metadata": {},
 "nbformat": 4,
 "nbformat_minor": 2
}`

	py, ok := transformIpynbToPython([]byte(sampleNotebook))
	if !ok {
		t.Fatal("expected transformIpynbToPython to succeed")
	}

	res := string(py)
	if !strings.Contains(res, "import math") {
		t.Error("expected import math in converted python")
	}
	if !strings.Contains(res, "def calculate(x):") {
		t.Error("expected def calculate(x) in converted python")
	}
	if !strings.Contains(res, "# %matplotlib inline") {
		t.Error("expected magic %matplotlib to be masked as comment")
	}
	if !strings.Contains(res, "# # Data Analysis") {
		t.Error("expected markdown cell to be masked as comment")
	}
}
