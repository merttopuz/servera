const express = require('express')
const mongoose = require('mongoose')

mongoose.connect(process.env.DB_CONNECTION)
express().listen(process.env.PORT || 3000)
